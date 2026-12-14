package cycles3d

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/oneo-dev/nsgo-cycles/pkg/geom"
	"github.com/oneo-dev/nsgo-cycles/pkg/mesh"
	"github.com/oneo-dev/nsgo-cycles/pkg/scene"
)

func readRoom(t *testing.T) *scene.Scene {
	t.Helper()
	s, err := ReadFile("testdata/room.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func convert(t *testing.T, s *scene.Scene, opts Options) *Result {
	t.Helper()
	res, err := Convert(context.Background(), s, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// project returns the files of res as a project file system.
func project(res *Result) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, data := range res.Files {
		fsys[name] = &fstest.MapFile{Data: data}
	}
	return fsys
}

// build parses the converted scene file and builds it as a game would.
func build(t *testing.T, res *Result) (*sceneformat.SceneDoc, *scenemodel.Built, *scenemodel.Assets) {
	t.Helper()
	doc, err := sceneformat.Parse(res.Files[res.ScenePath])
	if err != nil {
		t.Fatalf("parse %s: %v\n%s", res.ScenePath, err, res.Files[res.ScenePath])
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatal(err)
	}
	assets := scenemodel.NewAssets(project(res))
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	return doc, built, assets
}

func drawables(built *scenemodel.Built) map[string]*scenemodel.Drawable {
	m := map[string]*scenemodel.Drawable{}
	for _, d := range built.Drawables {
		m[d.Object] = d
	}
	return m
}

func near(a, b, eps float64) bool { return math.Abs(a-b) <= eps }

func TestConvertBuildsMeshesMaterialsLightsAndCamera(t *testing.T) {
	res := convert(t, readRoom(t), Options{Name: "room", Dir: "assets/room"})
	if res.ScenePath != "assets/room/room.scene.yaml" || res.ModelPath != "assets/room/room.glb" || res.SidecarPath != "" {
		t.Fatalf("paths %q %q %q", res.ScenePath, res.ModelPath, res.SidecarPath)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings: %q", res.Warnings)
	}
	_, built, _ := build(t, res)

	ds := drawables(built)
	want := map[string][3]float32{"Block": {0.8, 0.1, 0.05}, "Floor": {0.8, 0.8, 0.8}, "Panel": {0.2, 0.3, 0.8}}
	if len(ds) != len(want) {
		t.Fatalf("drawables %v, want %v", slices.Sorted(keys(ds)), slices.Sorted(keys(want)))
	}
	for name, col := range want {
		d := ds[name]
		if d == nil || len(d.Parts) != 1 {
			t.Fatalf("%s: drawable %+v", name, d)
		}
		bc := d.Parts[0].Material.BaseColor
		if !near(float64(bc.X), float64(col[0]), 1e-4) || !near(float64(bc.Y), float64(col[1]), 1e-4) || !near(float64(bc.Z), float64(col[2]), 1e-4) {
			t.Errorf("%s: base color %v, want %v", name, bc, col)
		}
		if d.Parts[0].Lightmap != nil {
			t.Errorf("%s: lightmap without baking", name)
		}
	}

	kinds := map[string]sceneformat.LightKind{}
	for _, l := range built.Lights {
		kinds[l.Object] = l.Doc.Kind
		if l.Doc.Bake != "" {
			t.Errorf("light %s: bake %q without baking", l.Object, l.Doc.Bake)
		}
	}
	if kinds["Sun"] != sceneformat.LightDirectional || kinds["Lamp"] != sceneformat.LightPoint || len(kinds) != 2 {
		t.Errorf("lights %v", kinds)
	}
	cam, ok := built.ActiveCameraObject()
	if !ok || cam.Object != "Camera" {
		t.Fatalf("active camera %+v %v", cam, ok)
	}
}

func TestConvertedSceneRenders(t *testing.T) {
	for _, baked := range []bool{false, true} {
		opts := Options{Name: "room"}
		if baked {
			opts.Bake = &BakeOptions{Size: 32, Samples: 16}
		}
		res := convert(t, readRoom(t), opts)
		doc, _, assets := build(t, res)
		img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 160, Height: 90})
		if err != nil {
			t.Fatal(err)
		}
		// The camera looks at the red block's front face; the floor fills the bottom corners.
		r, g, b, _ := img.At(80, 45).RGBA()
		if !(2*r > 3*g && 2*r > 3*b && r > 0x2000) {
			t.Errorf("baked %v: the center pixel %d %d %d is not the red block", baked, r>>8, g>>8, b>>8)
		}
		fr, fg, fb, _ := img.At(8, 86).RGBA()
		if fr < 0x2000 || !near(float64(fr), float64(fg), 0x1000) || !near(float64(fg), float64(fb), 0x1000) {
			t.Errorf("baked %v: the floor pixel %d %d %d is not lit gray", baked, fr>>8, fg>>8, fb>>8)
		}
	}
}

func TestBakeBindsLightmaps(t *testing.T) {
	res := convert(t, readRoom(t), Options{Name: "room", Dir: "assets", Bake: &BakeOptions{Size: 32, Samples: 16}})
	if res.SidecarPath != "assets/room.lightmaps.yaml" {
		t.Fatalf("sidecar path %q", res.SidecarPath)
	}
	sidecar, err := render3d.ParseLightmapSidecar(res.Files[res.SidecarPath])
	if err != nil {
		t.Fatal(err)
	}
	doc, built, _ := build(t, res)
	if doc.Lightmaps != res.SidecarPath {
		t.Errorf("scene names lightmaps %q", doc.Lightmaps)
	}
	if got := sceneformat.LightmapSceneHash(doc); sidecar.SceneHash != got {
		t.Errorf("scene hash %s, the scene's is %s", sidecar.SceneHash, got)
	}
	for name, d := range drawables(built) {
		for i, p := range d.Parts {
			if p.Lightmap == nil || p.Lightmap.Texture == nil || !p.Lightmap.FromSidecar {
				t.Errorf("%s part %d: no lightmap", name, i)
			} else if len(p.Mesh.UV2s) != len(p.Mesh.Positions) {
				t.Errorf("%s part %d: %d UV2s for %d vertices", name, i, len(p.Mesh.UV2s), len(p.Mesh.Positions))
			}
		}
	}
	for _, o := range doc.Layers[0].Objects {
		switch {
		case o.Light != nil && o.Light.Bake != "static":
			t.Errorf("light %s: bake %q", o.ID, o.Light.Bake)
		case o.Model != "" && (o.Lightmap == nil || !o.Lightmap.Static):
			t.Errorf("object %s: not marked static", o.ID)
		}
	}
	// The panel's lightmap follows its second UV map, which glTF holds as TEXCOORD_1; the primitives' only maps go to a UV2 buffer.
	sources := map[string]render3d.LightmapUV2SourceKind{}
	for _, o := range sidecar.Objects {
		sources[o.Object] = o.UV2.Source
	}
	if sources["Panel"] != render3d.LightmapUV2TexCoord1 || sources["Floor"] != render3d.LightmapUV2Bin || sources["Block"] != render3d.LightmapUV2Bin {
		t.Errorf("UV2 sources %v", sources)
	}

	// The floor's center lies under the block and its corner in the sun.
	var floor render3d.LightmapAtlasDoc
	for _, a := range sidecar.Atlases {
		if a.ID == "Floor" {
			floor = a
		}
	}
	img, err := png.Decode(bytes.NewReader(res.Files[floor.Path]))
	if err != nil {
		t.Fatal(err)
	}
	nrgba, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("floor lightmap is %T, want straight-alpha RGBM", img)
	}
	texel := func(x, y int) float32 {
		c := nrgba.NRGBAAt(x, y)
		v := render3d.DecodeRGBM([4]uint8{c.R, c.G, c.B, c.A}, 0)
		return (v.X + v.Y + v.Z) / 3
	}
	under, lit := texel(16, 16), texel(3, 3)
	// A sun of 3 W/m² straight down gives a lightmap value of 3/π ≈ 0.95 on open floor, plus the lamp and the sky.
	if !(lit > 0.9 && lit < 2) || !(under < lit/4) {
		t.Errorf("floor lightmap under the block %g, in the open %g", under, lit)
	}
}

func TestConvertIsDeterministic(t *testing.T) {
	opts := Options{Name: "room", Bake: &BakeOptions{Size: 16, Samples: 4, Denoise: true}}
	a := convert(t, readRoom(t), opts)
	opts.Bake.Threads = 1
	b := convert(t, readRoom(t), opts)
	if len(a.Files) != len(b.Files) {
		t.Fatalf("%d files, then %d", len(a.Files), len(b.Files))
	}
	for name, data := range a.Files {
		if !bytes.Equal(data, b.Files[name]) {
			t.Errorf("%s differs between conversions", name)
		}
	}
}

func TestBakeHDR(t *testing.T) {
	res := convert(t, readRoom(t), Options{Name: "room", Bake: &BakeOptions{Size: 16, Samples: 4, Format: FormatHDR}})
	for _, a := range res.Sidecar.Atlases {
		if a.Encoding != FormatHDR || !strings.HasSuffix(a.Path, ".hdr") || !bytes.HasPrefix(res.Files[a.Path], []byte("#?")) {
			t.Errorf("atlas %+v", a)
		}
	}
	_, built, _ := build(t, res)
	if !built.HasLightmaps() {
		t.Error("no lightmaps")
	}
}

// TestTransforms checks that objects, lights and cameras keep their place and direction through the change from Z up to Y up, under a parent that turns and scales.
func TestTransforms(t *testing.T) {
	s := scene.New()
	rig := scene.DefaultObject()
	rig.Location, rig.Rotation, rig.Scale = geom.Vec3{X: 1, Y: 2, Z: 3}, geom.Vec3{X: 20, Y: -35, Z: 110}, geom.Splat3(2)
	s.Objects["Rig"] = &rig
	s.Meshes["Box"] = scene.NewPrimitiveMesh(mesh.Cube{Size: 1})
	box := scene.DefaultObject()
	box.Parent, box.Mesh = "Rig", "Box"
	box.Location, box.Rotation, box.Scale = geom.Vec3{X: -1, Y: 0.5, Z: 2}, geom.Vec3{X: 90, Y: 45, Z: -30}, geom.Vec3{X: 1, Y: 1, Z: 1}
	s.Objects["Box"] = &box
	spot := scene.DefaultLight(scene.LightSpot)
	s.Lights["Spot"] = &spot
	so := scene.DefaultObject()
	so.Parent, so.Light, so.Location, so.Rotation = "Rig", "Spot", geom.Vec3{X: 3, Y: -2, Z: 1}, geom.Vec3{X: 15, Y: 70, Z: 5}
	s.Objects["Spot"] = &so
	cam := scene.DefaultCamera()
	s.Cameras["Cam"] = &cam
	co := scene.DefaultObject()
	co.Camera, co.Location, co.Rotation = "Cam", geom.Vec3{X: 4, Y: -6, Z: 2}, geom.Vec3{X: 80, Y: 0, Z: 35}
	s.Objects["Cam"] = &co
	res := convert(t, s, Options{})
	doc, _, _ := build(t, res)

	toY := func(v geom.Vec3) math3d.Vec3 { return math3d.Vec3{X: float32(v.X), Y: float32(v.Z), Z: float32(-v.Y)} }
	closeTo := func(what string, got, want math3d.Vec3) {
		t.Helper()
		if got.Sub(want).Len() > 1e-4*max(1, want.Len()) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	for _, o := range doc.Layers[0].Objects {
		tr := sceneformat.ObjectLocalTransform3D(&o)
		w := s.WorldMatrix(o.ID)
		switch o.ID {
		case "Box":
			for _, p := range []geom.Vec3{{}, {X: 0.5, Y: 0.5, Z: 0.5}, {X: -0.5, Y: 0.25}} {
				closeTo("box point", tr.TransformPoint(toY(p)), toY(w.MulPoint(p)))
			}
		case "Spot", "Cam":
			closeTo(o.ID+" position", tr.TransformPoint(math3d.Vec3{}), toY(w.MulPoint(geom.Vec3{})))
			closeTo(o.ID+" forward", tr.TransformDir(math3d.Vec3{Z: -1}).Norm(), toY(w.MulDir(geom.Vec3{Z: -1}).Normalize()))
			closeTo(o.ID+" up", tr.TransformDir(math3d.Vec3{Y: 1}).Norm(), toY(w.MulDir(geom.Vec3{Y: 1}).Normalize()))
		default:
			t.Errorf("unexpected object %s", o.ID)
		}
	}
}

func TestEulerXYZ(t *testing.T) {
	for _, a := range [][3]float64{{0, 0, 0}, {0.3, -0.7, 2.9}, {-3, 1.2, 0.1}, {0.4, math.Pi / 2, 0}, {-0.8, -math.Pi / 2, 0}, {1, math.Pi / 2, 0.5}} {
		r := geom.QuatAxisAngle(geom.ZAxis, a[2]).Mul(geom.QuatAxisAngle(geom.YAxis, a[1])).Mul(geom.QuatAxisAngle(geom.XAxis, a[0])).Mat3()
		x, y, z := eulerXYZ(r)
		back := geom.QuatAxisAngle(geom.ZAxis, z).Mul(geom.QuatAxisAngle(geom.YAxis, y)).Mul(geom.QuatAxisAngle(geom.XAxis, x)).Mat3()
		if !back.ApproxEqual(r, 1e-9) {
			t.Errorf("%v: angles %v %v %v give another rotation", a, x, y, z)
		}
	}
}

func TestLights(t *testing.T) {
	s := scene.New()
	add := func(name string, l scene.Light) {
		s.Lights[name] = &l
		o := scene.DefaultObject()
		o.Light = name
		s.Objects[name] = &o
	}
	point := scene.DefaultLight(scene.LightPoint)
	point.Color = scene.Color{R: 2, G: 1, B: 0.5}
	add("Point", point)
	spot := scene.DefaultLight(scene.LightSpot)
	spot.SpotSize, spot.SpotBlend = 60, 0.5
	add("Spot", spot)
	sun := scene.DefaultLight(scene.LightSun)
	sun.Power = 4
	add("Sun", sun)
	area := scene.DefaultLight(scene.LightArea)
	area.Power, area.Width, area.Height = 100, 2, 0.5
	add("Area", area)
	disk := scene.DefaultLight(scene.LightArea)
	disk.Shape, disk.Radius = scene.AreaDisk, 1
	add("Disk", disk)
	res := convert(t, s, Options{})
	doc, _, _ := build(t, res)
	lights := map[string]*sceneformat.LightDoc{}
	for _, o := range doc.Layers[0].Objects {
		lights[o.ID] = o.Light
	}
	check := func(name string, got, want float64) {
		t.Helper()
		if !near(got, want, 1e-4*max(1, math.Abs(want))) {
			t.Errorf("%s: %g, want %g", name, got, want)
		}
	}
	// A 1000 W point light of color (2, 1, 0.5) has intensity 1000/4π × 2 in color (1, 0.5, 0.25).
	check("point intensity", float64(*lights["Point"].Intensity), 1000/(4*math.Pi)*2)
	if c := lights["Point"].Color; c != "#ffbc89" {
		t.Errorf("point color %s", c)
	}
	check("spot outer cone", float64(*lights["Spot"].OuterCone), 30)
	check("spot inner cone", float64(lights["Spot"].InnerCone), math.Acos(math.Cos(math.Pi/6)+0.5*(1-math.Cos(math.Pi/6)))*180/math.Pi)
	check("sun intensity", float64(*lights["Sun"].Intensity), 4)
	check("area intensity", float64(*lights["Area"].Intensity), 100/math.Pi)
	if sz := lights["Area"].Size; sz != [2]float32{2, 0.5} {
		t.Errorf("area size %v", sz)
	}
	check("disk side", float64(lights["Disk"].Size[0]), math.Sqrt(math.Pi))
	if !slices.ContainsFunc(res.Warnings, func(w string) bool { return strings.Contains(w, "Disk") }) {
		t.Errorf("no warning for the disk light: %q", res.Warnings)
	}
}

func TestBakeSkipsObjectsWithoutUVMap(t *testing.T) {
	s := readRoom(t)
	res := convert(t, s, Options{Bake: &BakeOptions{Size: 8, Samples: 1, UVMap: "Lightmap"}})
	var baked []string
	for _, a := range res.Sidecar.Atlases {
		baked = append(baked, a.ID)
	}
	if !slices.Equal(baked, []string{"Panel"}) {
		t.Errorf("baked %v", baked)
	}
	for _, name := range []string{"Block", "Floor"} {
		if !slices.ContainsFunc(res.Warnings, func(w string) bool { return strings.HasPrefix(w, "object "+name+": no lightmap") }) {
			t.Errorf("no warning for %s: %q", name, res.Warnings)
		}
	}
}

func TestConvertRefusesBadOptions(t *testing.T) {
	s := readRoom(t)
	for _, opts := range []Options{
		{Dir: "../out"},
		{Dir: "/abs"},
		{Name: "a/b"},
		{Bake: &BakeOptions{Format: "exr"}},
		{Bake: &BakeOptions{Size: -1}},
	} {
		if _, err := Convert(context.Background(), s, opts); err == nil {
			t.Errorf("%+v: no error", opts)
		}
	}
}

func TestConvertStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Convert(ctx, readRoom(t), Options{Bake: &BakeOptions{Size: 64, Samples: 64}}); err == nil {
		t.Error("no error")
	}
}

func keys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
