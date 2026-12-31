package lightbake

import (
	"encoding/binary"
	"fmt"
	"image/color"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"

	"github.com/nsgo-dev/nsgo/gpu"
)

// passCase is a render that exercises some of the ways light reaches a pixel.
type passCase struct {
	name  string
	scene *Scene
	cam   *scene3d.Camera
	opts  CameraRenderOptions
}

// passCases covers every lobe, light and special path RenderCamera knows, in images small enough to render several times.
func passCases(t *testing.T) []passCase {
	t.Helper()
	at := func(x, y, z, s float32) math3d.Mat4 {
		return math3d.Translate(math3d.Vec3{X: x, Y: y, Z: z}).Mul(math3d.Scale(math3d.Vec3{X: s, Y: s, Z: s}))
	}
	glass := cornerScene()
	glass.Lights = append(glass.Lights,
		StaticLight{Kind: LightSpot, Position: math3d.Vec3{X: -0.4, Y: 2, Z: 0.6}, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3{X: 1, Y: 0.8, Z: 0.6}, Intensity: 9, InnerConeAngle: 0.3, OuterConeAngle: 0.6},
		StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{X: 0.2, Y: -1, Z: -0.1}.Norm(), Color: math3d.Vec3One(), Intensity: 0.6, Angle: 0.05})

	mapped := cornerScene()
	bumps := halvesImage(color.NRGBA{R: 200, G: 128, B: 220, A: 255}, color.NRGBA{R: 40, G: 90, B: 200, A: 255})
	for i := range 2 {
		m := &mapped.Meshes[i]
		m.Mesh.Tangents = slices.Repeat([]math3d.Vec4{{X: 1, W: 1}}, 4)
		m.Material.NormalTexture, m.Material.NormalScale = bumps, 1
		m.Material.Roughness, m.Material.Clearcoat, m.Material.ClearcoatRoughness = 0.35, 0.5, 0.2
	}
	mapped.Meshes[1].Material.Transmission = 0.4
	mapped.Meshes[1].Material.DoubleSided = true

	layered := cornerScene()
	layered.Meshes[0].Material.Sheen = render3d.SheenFeature{Color: [3]float32{0.4, 0.3, 0.6}, Roughness: 0.4}
	layered.Meshes[1].Material.Subsurface = render3d.SubsurfaceFeature{Amount: 0.6, Color: [3]float32{1, 0.4, 0.2}}
	layered.Meshes[1].Material.DoubleSided = true
	layered.Meshes[3].Material.Anisotropy = render3d.AnisotropyFeature{Strength: 0.7, Rotation: 0.4}
	layered.Meshes[4].Material = Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.5, Z: 0.4}, Roughness: 0.4, Subsurface: render3d.SubsurfaceFeature{Amount: 0.8, Color: [3]float32{1, 0.3, 0.2}, Radius: 0.3}}

	wax := cornerScene()
	wax.Meshes[4].Mesh, wax.Meshes[4].World = closedBoxMesh(0.3, 0.3, 0.2), at(-0.4, 0.32, 0.6, 1)
	wax.Meshes[4].Material = Material{BaseColor: math3d.Vec3{X: 0.85, Y: 0.7, Z: 0.55}, Roughness: 0.35, IOR: 1.4, Subsurface: render3d.SubsurfaceFeature{Amount: 0.9, Color: [3]float32{1, 0.4, 0.15}, Radius: 0.15}}

	effects := cornerScene()
	card := func(name string, x, z float32, m Material) StaticMesh {
		return StaticMesh{Object: name, Mesh: cameraQuad(0.6), World: at(x, 0.6, z, 1), Material: m}
	}
	overlay := Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.2, Z: 0.1}, Alpha: 0.6, AlphaMode: render3d.AlphaBlend, Unlit: true, DoubleSided: true, overlay: true}
	effects.Meshes = append(effects.Meshes,
		card("glow", -0.9, 1.3, Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.6, Z: 0.2}, Roughness: 0.3, Emissive: math3d.Vec3{Z: 0.2}, Alpha: 0.7, AlphaMode: render3d.AlphaBlend, Blend: scenemodel.MaterialBlendAdd, DoubleSided: true}),
		card("tint", -0.2, 1.4, Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.4, Z: 0.4}, Alpha: 1, AlphaMode: render3d.AlphaBlend, Blend: scenemodel.MaterialBlendMultiply, Unlit: true, DoubleSided: true}),
		card("haze", 0.4, 1.5, Material{BaseColor: math3d.Vec3{X: 0.3, Y: 0.4, Z: 0.5}, Roughness: 0.6, Alpha: 1, AlphaMode: render3d.AlphaBlend, Blend: scenemodel.MaterialBlendScreen, DoubleSided: true}),
		card("label", 0.9, 1.1, overlay),
		StaticMesh{Object: "sign", Mesh: cameraQuad(0.4), World: at(0.9, 1.2, -0.8, 1), Material: Material{BaseColor: math3d.Vec3{X: 0.2, Y: 0.9, Z: 0.3}, Unlit: true, DoubleSided: true}},
	)

	// Neither light with an extent is blocked by the gold ball, so sampled rays find both past it.
	masked := cornerScene()
	masked.Meshes[3].Layer = 2
	masked.Lights[1].ShadowMask = 1
	masked.Lights = append(masked.Lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: 0.4, Y: 1.2, Z: 0.9}, Color: math3d.Vec3{X: 0.3, Y: 0.6, Z: 1}, Intensity: 3, Radius: 0.3, ShadowMask: 1})

	inside := scene3d.NewPerspectiveCamera(math3d.Vec3{X: -0.4, Y: 0.3, Z: 0.6}, math3d.DegToRad(80), 4.0/3.0, 0.01, 50)
	inside.LookAt(math3d.Vec3{X: 0.2, Y: 0.3, Z: 0.4}, math3d.Vec3Up())

	base := CameraRenderOptions{Width: 32, Height: 24, Samples: 6, Seed: 11}
	with := func(set func(*CameraRenderOptions)) CameraRenderOptions {
		o := base
		set(&o)
		return o
	}
	cam := cornerCamera()
	return []passCase{
		{"corner", cornerScene(), cam, base},
		{"direct only", cornerScene(), cam, with(func(o *CameraRenderOptions) { o.DirectOnly = true })},
		{"lens", cornerScene(), cam, with(func(o *CameraRenderOptions) {
			o.DepthOfField = &render3d.DepthOfFieldConfig{FocusDistance: 3, FocusRange: 1, MaxBlurRadius: 2, Near: 0.1, Far: 100}
		})},
		{"adaptive", cornerScene(), cam, with(func(o *CameraRenderOptions) { o.Samples, o.AdaptiveError = 48, 0.2 })},
		{"alpha", alphaCornerScene(), cam, with(func(o *CameraRenderOptions) { *o = allLightPaths(*o) })},
		{"matte paths", cornerScene(), cam, with(func(o *CameraRenderOptions) { o.DisableReflectiveCaustics, o.ClampDirect = true, 2 })},
		{"mapped", mapped, cam, base},
		{"mapped direct", mapped, cam, with(func(o *CameraRenderOptions) { o.DirectOnly = true })},
		{"layered", layered, cam, base},
		{"layered direct", layered, cam, with(func(o *CameraRenderOptions) { o.DirectOnly = true })},
		{"wax", wax, cam, with(func(o *CameraRenderOptions) { o.RandomWalkSubsurface = &RandomWalkSubsurfaceOptions{} })},
		{"wax direct", wax, cam, with(func(o *CameraRenderOptions) {
			o.RandomWalkSubsurface, o.DirectOnly = &RandomWalkSubsurfaceOptions{}, true
		})},
		{"caustics", glass, cam, with(func(o *CameraRenderOptions) {
			o.TransmissiveShadows, o.Caustics, o.Bounces = true, &CausticsOptions{Photons: 8000}, 4
		})},
		{"wax caustics", wax, cam, with(func(o *CameraRenderOptions) {
			o.RandomWalkSubsurface, o.Caustics = &RandomWalkSubsurfaceOptions{}, &CausticsOptions{Photons: 8000}
		})},
		{"effects", effects, cam, base},
		{"shadow masks", masked, cam, base},
		{"shadow masks, limited paths", masked, cam, with(func(o *CameraRenderOptions) { *o = allLightPaths(*o) })},
		{"ray flags", flaggedScene(t), cam, with(func(o *CameraRenderOptions) { o.TransparentBounces = 3 })},
		{"inside glass", cornerScene(), inside, with(func(o *CameraRenderOptions) { o.Bounces = 5 })},
	}
}

// allPasses asks for every pass of c and puts each of its scene's light sources into one of three groups, or into none.
func allPasses(c passCase) CameraRenderOptions {
	o := c.opts
	o.Passes = PassLight | PassData
	for i := range c.scene.Lights {
		c.scene.Lights[i].object = fmt.Sprintf("light%d", i)
	}
	o.LightGroups = &CameraLightGroups{{Name: "key", Objects: []string{"light0"}}, {Name: "props", Objects: []string{"lamp", "glow", "sign"}}, {Name: "sky", Environment: true}}
	return o
}

// lobeLight returns the light a lobe pass stands for at pixel i.
func lobeLight(p *CameraLobePass, i int) math3d.Vec3 {
	return mulVec3(p.Direct[i].Add(p.Indirect[i]), p.Color[i])
}

// assertSum checks that got is want up to the rounding of a pixel's sum.
func assertSum(t *testing.T, what string, i int, got, want math3d.Vec3) {
	t.Helper()
	for _, c := range [][2]float32{{got.X, want.X}, {got.Y, want.Y}, {got.Z, want.Z}} {
		if d := math.Abs(float64(c[0] - c[1])); !(d <= 2e-5*math.Abs(float64(c[1]))+1e-6) {
			t.Fatalf("%s of pixel %d add up to %v, want %v", what, i, got, want)
		}
	}
}

func assertPassesAddUp(t *testing.T, img *CameraImage) {
	t.Helper()
	p := img.Passes
	for i, want := range img.Pix {
		sum := lobeLight(&p.Diffuse, i).Add(lobeLight(&p.Glossy, i)).Add(lobeLight(&p.Transmission, i)).Add(p.Emission[i]).Add(p.Environment[i])
		assertSum(t, "light passes", i, sum, want)
		sum = p.Ungrouped[i]
		for _, g := range p.LightGroups {
			sum = sum.Add(g[i])
		}
		assertSum(t, "light groups", i, sum, want)
	}
}

// TestPassesAddUpToImage renders every case without passes, with them, and with them on other worker counts: the passes must leave the image alone bit for bit, add up to it both by lobe and by light group, and not depend on the workers.
func TestPassesAddUpToImage(t *testing.T) {
	for _, c := range passCases(t) {
		t.Run(c.name, func(t *testing.T) {
			plain := renderPaths(t, c.scene, c.cam, c.opts)
			if plain.Passes != nil {
				t.Fatal("passes without asking for any")
			}
			o := allPasses(c)
			o.Workers = 1
			img := renderPaths(t, c.scene, c.cam, o)
			assertImagesBitIdentical(t, plain, img)
			if !slices.Equal(plain.Alpha, img.Alpha) || !reflect.DeepEqual(plain.SamplePlan, img.SamplePlan) {
				t.Fatal("passes change the alpha or the sample plan")
			}
			assertPassesAddUp(t, img)
			for _, workers := range []int{1, 5} {
				o.Workers = workers
				if again := renderPaths(t, c.scene, c.cam, o); !reflect.DeepEqual(img, again) {
					t.Fatalf("a second render with %d workers differs", workers)
				}
			}
		})
	}
}

// TestPassesReplaySamplePlan replays an adaptive render's sample counts.
func TestPassesReplaySamplePlan(t *testing.T) {
	c := passCases(t)[3]
	o := allPasses(c)
	img := renderPaths(t, c.scene, c.cam, o)
	o.AdaptiveError, o.SamplePlan = 0, img.SamplePlan
	if replay := renderPaths(t, c.scene, c.cam, o); !reflect.DeepEqual(img, replay) {
		t.Fatal("a replayed sample plan gives other passes")
	}
}

// TestPassSelection checks that a render holds the passes it was asked for and no others, with the values they have beside the rest.
func TestPassSelection(t *testing.T) {
	c := passCases(t)[0]
	all := renderPaths(t, c.scene, c.cam, allPasses(c)).Passes
	o := c.opts
	o.Passes = PassGlossy | PassDepth
	got := renderPaths(t, c.scene, c.cam, o).Passes
	if want := (&CameraPassImages{Glossy: all.Glossy, Depth: all.Depth, Coverage: all.Coverage}); !reflect.DeepEqual(got, want) {
		t.Fatal("glossy and depth alone are not what they are among all passes")
	}
	o.Passes = PassDepth | PassAlbedo
	got = renderPaths(t, c.scene, c.cam, o).Passes
	if want := (&CameraPassImages{Depth: all.Depth, Albedo: all.Albedo, Coverage: all.Coverage}); !reflect.DeepEqual(got, want) {
		t.Fatal("data passes alone are not what they are among all passes")
	}
	o.Passes, o.LightGroups = 0, &CameraLightGroups{{Name: "sky", Environment: true}}
	got = renderPaths(t, c.scene, c.cam, o).Passes
	if !reflect.DeepEqual(got.LightGroups[0], all.LightGroups[2]) || got.Coverage != nil || got.Emission != nil {
		t.Fatal("light groups alone hold something else")
	}
	o.LightGroups = &CameraLightGroups{}
	explicit := renderPaths(t, c.scene, c.cam, o)
	if !reflect.DeepEqual(explicit, renderPaths(t, c.scene, c.cam, c.opts)) || explicit.Passes != nil {
		t.Fatal("naming the defaults changes the render")
	}
}

func TestPassValidation(t *testing.T) {
	hw := new(gpu.HardwareRenderer)
	for name, tc := range map[string]struct {
		set func(*CameraRenderOptions)
		err string
	}{
		"unknown pass":  {func(o *CameraRenderOptions) { o.Passes = 1 << 15 }, "unknown camera passes 0x8000"},
		"unnamed group": {func(o *CameraRenderOptions) { o.LightGroups = &CameraLightGroups{{Environment: true}} }, "group 0 has no name"},
		"empty group":   {func(o *CameraRenderOptions) { o.LightGroups = &CameraLightGroups{{Name: "a"}} }, `"a" is empty`},
		"same name": {func(o *CameraRenderOptions) {
			o.LightGroups = &CameraLightGroups{{Name: "a", Environment: true}, {Name: "a", Objects: []string{"x"}}}
		}, `"a" is defined twice`},
		"two skies": {func(o *CameraRenderOptions) {
			o.LightGroups = &CameraLightGroups{{Name: "a", Environment: true}, {Name: "b", Environment: true}}
		}, `environment is in camera light groups "a" and "b"`},
		"object twice": {func(o *CameraRenderOptions) {
			o.LightGroups = &CameraLightGroups{{Name: "a", Objects: []string{"x"}}, {Name: "b", Objects: []string{"x"}}}
		}, `object "x" is listed twice`},
		"light pass on GPU shading": {func(o *CameraRenderOptions) {
			o.Hardware, o.HardwareShadows, o.HardwareShading, o.Passes = hw, true, true, PassDiffuse
		}, "HardwareShading"},
		"light group on GPU shading": {func(o *CameraRenderOptions) {
			o.Hardware, o.HardwareShadows, o.HardwareShading, o.LightGroups = hw, true, true, &CameraLightGroups{{Name: "a", Environment: true}}
		}, "HardwareShading"},
		"data pass on GPU shading": {func(o *CameraRenderOptions) {
			o.Hardware, o.HardwareShadows, o.HardwareShading, o.Passes = hw, true, true, PassData
		}, ""},
		"light pass on GPU rays": {func(o *CameraRenderOptions) { o.Hardware, o.HardwareShadows, o.Passes = hw, true, PassLight }, ""},
	} {
		o := CameraRenderOptions{Width: 1, Height: 1}
		tc.set(&o)
		_, err := o.normalized()
		if tc.err == "" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		} else if err == nil || !strings.HasPrefix(err.Error(), "lightbake: ") || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.err)
		}
	}
}

// TestLightGroupsMatchSoloRenders compares each group with a render of its lights alone. Every sampled direction is the same in both, so they agree but for rounding.
func TestLightGroupsMatchSoloRenders(t *testing.T) {
	inf := float32(math.Inf(1))
	scene := cornerScene()
	scene.Lights = []StaticLight{
		{Kind: LightPoint, Position: math3d.Vec3{X: 1, Y: 1, Z: 1}, Color: math3d.Vec3{X: 1, Y: 0.5, Z: 0.2}, Intensity: 4, object: "warm"},
		{Kind: LightPoint, Position: math3d.Vec3{X: -0.5, Y: 1.4, Z: 1.2}, Color: math3d.Vec3{X: 0.2, Y: 0.4, Z: 1}, Intensity: 3, object: "cold"},
	}
	black := scene.Sky
	black.Gradient, black.SolidColor = false, math3d.Vec3{}
	dark := func(s *Scene) { s.Meshes[2].Material.Emissive = math3d.Vec3One().Scale(2e-6) }
	o := CameraRenderOptions{Width: 24, Height: 18, Samples: 8, Bounces: 3, ClampDirect: inf, ClampIndirect: inf,
		LightGroups: &CameraLightGroups{{Name: "warm", Objects: []string{"warm"}}, {Name: "sky", Environment: true}, {Name: "lamp", Objects: []string{"lamp"}}}}
	img := renderPaths(t, scene, cornerCamera(), o)
	o.LightGroups = nil
	for name, tc := range map[string]struct {
		got  []math3d.Vec3
		only func(*Scene)
	}{
		"warm": {img.Passes.LightGroups[0], func(s *Scene) { s.Lights, s.Sky = s.Lights[:1], black; dark(s) }},
		"cold": {img.Passes.Ungrouped, func(s *Scene) { s.Lights, s.Sky = s.Lights[1:], black; dark(s) }},
		"sky":  {img.Passes.LightGroups[1], func(s *Scene) { s.Lights = nil; dark(s) }},
		"lamp": {img.Passes.LightGroups[2], func(s *Scene) { s.Lights, s.Sky = nil, black }},
	} {
		solo := *scene
		solo.Meshes = slices.Clone(scene.Meshes)
		tc.only(&solo)
		want := renderPaths(t, &solo, cornerCamera(), o)
		var sum float64
		for i, w := range want.Pix {
			sum += float64(luminance(w))
			if d := tc.got[i].Sub(w).Len(); !(d <= 1e-3*w.Len()+1e-4) {
				t.Fatalf("%s: group pixel %d = %v, alone %v", name, i, tc.got[i], w)
			}
		}
		if !(sum > 1) {
			t.Fatalf("%s: the light alone gives nothing", name)
		}
	}
}

// TestLightGroupsKeepSourcesApart gives every kind of source a color channel of its own, so light recorded for the wrong source shows in a channel its group cannot have, which the sum of the groups would hide.
func TestLightGroupsKeepSourcesApart(t *testing.T) {
	for _, c := range passCases(t) {
		if !slices.Contains([]string{"corner", "alpha", "mapped", "caustics", "ray flags"}, c.name) {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			s := c.scene
			// The caustics scene has a spot light, which takes the lamp's channel so that the photons of two lights are told apart.
			spot := slices.IndexFunc(s.Lights, func(l StaticLight) bool { return l.Kind == LightSpot })
			o := allPasses(c)
			groups := CameraLightGroups{{Name: "red"}, {Name: "green", Objects: []string{"lamp"}}, {Name: "blue", Environment: true}}
			for i := range s.Lights {
				s.Lights[i].Color = math3d.Vec3{X: 1}
				if i == spot {
					s.Lights[i].Color = math3d.Vec3{Y: 1}
					groups[1].Objects = append(groups[1].Objects, s.Lights[i].object)
				} else {
					groups[0].Objects = append(groups[0].Objects, s.Lights[i].object)
				}
			}
			for i := range s.Meshes {
				if m := &s.Meshes[i].Material; m.Emissive != (math3d.Vec3{}) {
					m.Emissive = math3d.Vec3{Y: 4}
					if spot >= 0 {
						m.Emissive = math3d.Vec3{}
					}
				}
			}
			s.Sky = Sky{Enabled: true, SolidColor: math3d.Vec3{Z: 1}, Intensity: 1}
			o.LightGroups = &groups
			img := renderPaths(t, s, c.cam, o)
			assertPassesAddUp(t, img)
			var lit math3d.Vec3
			for i, want := range img.Pix {
				lit = lit.Add(want)
				for g, pure := range []math3d.Vec3{{X: want.X}, {Y: want.Y}, {Z: want.Z}} {
					assertSum(t, groups[g].Name+" light", i, img.Passes.LightGroups[g][i], pure)
				}
			}
			if !(lit.X > 1 && lit.Y > 1 && lit.Z > 1) {
				t.Fatalf("a source gives no light: %v", lit)
			}
		})
	}
}

// TestLobePassesOfHiddenEmitter lights a floor by a panel that one kind of ray does not see: the lobes that send such rays get nothing from it.
func TestLobePassesOfHiddenEmitter(t *testing.T) {
	for hidden, name := range map[scenemodel.RayKinds]string{scenemodel.RayGlossy: "glossy", scenemodel.RayDiffuse: "diffuse"} {
		scene := &Scene{Meshes: []StaticMesh{
			{Object: "floor", Mesh: cameraQuad(4), Material: Material{BaseColor: math3d.Vec3{X: 0.6, Y: 0.4, Z: 0.3}, Roughness: 0.4}},
			{Object: "panel", Mesh: cameraQuad(0.8), World: math3d.Translate(math3d.Vec3{X: 1.2, Z: 1.5}).Mul(math3d.RotateX(math.Pi)), Material: Material{Emissive: math3d.Vec3{X: 2, Y: 2, Z: 2}}, rays: scenemodel.RayFlags{Hidden: hidden}},
		}}
		img := renderPaths(t, scene, floorCamera(), CameraRenderOptions{Width: 8, Height: 8, Samples: 32, DirectOnly: true, Passes: PassLight})
		var diffuse, glossy float64
		for i := range img.Pix {
			diffuse += float64(luminance(lobeLight(&img.Passes.Diffuse, i)))
			glossy += float64(luminance(lobeLight(&img.Passes.Glossy, i)))
		}
		if hidden == scenemodel.RayDiffuse {
			diffuse, glossy = glossy, diffuse
		}
		if glossy != 0 || !(diffuse > 0) {
			t.Errorf("hidden from %s rays: that lobe gives %v, the other %v", name, glossy, diffuse)
		}
	}
}

// TestLobePassesMatchBSDF lights a plane with one sun and compares its lobe passes with the lobes of render3d.EvaluatePBR.
func TestLobePassesMatchBSDF(t *testing.T) {
	sun := StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{X: 0.5, Z: -1}.Norm(), Color: math3d.Vec3{X: 1, Y: 0.9, Z: 0.8}, Intensity: 3}
	base := math3d.Vec3{X: 0.6, Y: 0.3, Z: 0.1}
	for name, m := range map[string]Material{
		"plastic": {BaseColor: base, Roughness: 0.4},
		"coated":  {BaseColor: base, Roughness: 0.6, Clearcoat: 1, ClearcoatRoughness: 0.3},
		"metal":   {BaseColor: base, Roughness: 0.3, Metallic: 1},
		"glass":   {BaseColor: base, Roughness: 0.3, Transmission: 0.7, IOR: 1.4},
	} {
		scene := &Scene{Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(10), Material: m}}, Lights: []StaticLight{sun}}
		img := renderPaths(t, scene, frontCamera(), CameraRenderOptions{Width: 4, Height: 4, Samples: 2, Passes: PassLight})
		n, l := math3d.Vec3{Z: 1}, sun.Direction.Scale(-1)
		s := newSurface(&m, base, 1)
		diffuse, glossy := pbrLobes(n, n, l, &s.pbr)
		light := sun.Color.Scale(sun.Intensity * n.Dot(l))
		p := img.Passes
		for i := range img.Pix {
			if d, g := lobeLight(&p.Diffuse, i), lobeLight(&p.Glossy, i); !(d.Sub(mulVec3(diffuse, light)).Len() <= 1e-5) || !(g.Sub(mulVec3(glossy, light)).Len() <= 1e-5) {
				t.Fatalf("%s: diffuse %v glossy %v, want %v %v", name, d, g, mulVec3(diffuse, light), mulVec3(glossy, light))
			}
			if p.Diffuse.Indirect[i] != (math3d.Vec3{}) || p.Glossy.Indirect[i] != (math3d.Vec3{}) || lobeLight(&p.Transmission, i) != (math3d.Vec3{}) {
				t.Fatalf("%s: a lone plane has indirect or transmitted light", name)
			}
			if want := base.Scale((1 - m.Metallic) * (1 - m.Transmission)); !(p.Diffuse.Color[i].Sub(want).Len() <= 1e-6) {
				t.Fatalf("%s: diffuse color %v, want %v", name, p.Diffuse.Color[i], want)
			}
			if want := base.Scale((1 - m.Metallic) * m.Transmission); !(p.Transmission.Color[i].Sub(want).Len() <= 1e-6) {
				t.Fatalf("%s: transmission color %v, want %v", name, p.Transmission.Color[i], want)
			}
		}
	}
}

// TestEvalGlossyUnderSheen checks the glossy lobes a sheen layer dims on a metal, which has no diffuse lobe: in the channels its color leaves out they are all the light there is.
func TestEvalGlossyUnderSheen(t *testing.T) {
	n, v, l := math3d.Vec3{Z: 1}, math3d.Vec3{X: 0.5, Z: 1}.Norm(), math3d.Vec3{X: -0.2, Y: 0.4, Z: 1}.Norm()
	for hole := range 3 {
		m := Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.6, Z: 0.3}, Metallic: 1, Roughness: 0.4, Clearcoat: 0.5, Sheen: render3d.SheenFeature{Color: [3]float32{0.8, 0.5, 0.3}, Roughness: 0.5}}
		m.Sheen.Color[hole] = 0
		s := newSurface(&m, m.BaseColor, n.Dot(v))
		all, glossy := s.evalReflect(n, v, l), s.evalGlossy(n, v, l)
		for ch := range 3 {
			a, g := vec3Axis(all, ch), vec3Axis(glossy, ch)
			if ch == hole && !(math.Abs(float64(a-g)) <= 1e-6*float64(a)) {
				t.Errorf("channel %d without sheen: glossy %v of %v", ch, g, a)
			}
			if ch != hole && !(g > 0 && g < a) {
				t.Errorf("channel %d with sheen: glossy %v of %v", ch, g, a)
			}
		}
	}
}

// TestLobePassesUnbiased compares the light of each lobe of a lone surface under an area light and an emissive panel when light sampling and BSDF sampling share it with what light sampling alone gives, as DirectOnly does.
func TestLobePassesUnbiased(t *testing.T) {
	plastic := Material{BaseColor: math3d.Vec3{X: 0.6, Y: 0.4, Z: 0.3}, Roughness: 0.4, Clearcoat: 0.5, ClearcoatRoughness: 0.3}
	mapped := plastic
	tilt := color.NRGBA{R: 200, G: 128, B: 220, A: 255}
	mapped.NormalTexture, mapped.NormalScale = halvesImage(tilt, tilt), 1
	fuzzy := Material{BaseColor: plastic.BaseColor, Roughness: 0.4, Sheen: render3d.SheenFeature{Color: [3]float32{0.5, 0.2, 0.4}, Roughness: 0.5}, Subsurface: render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 0.5, 0.5}, Radius: 1}}
	for name, m := range map[string]Material{"plastic": plastic, "mapped": mapped, "sheen and subsurface": fuzzy} {
		floor := StaticMesh{Object: "floor", Mesh: cameraQuad(4), Material: m}
		floor.Mesh.Tangents = slices.Repeat([]math3d.Vec4{{X: 1, W: 1}}, 4)
		scene := &Scene{
			Meshes: []StaticMesh{floor, {Object: "panel", Mesh: cameraQuad(0.8), World: math3d.Translate(math3d.Vec3{X: 1.2, Z: 1.5}).Mul(math3d.RotateX(math.Pi)), Material: Material{Emissive: math3d.Vec3{X: 2, Y: 2, Z: 2}}}},
			Lights: []StaticLight{{Kind: LightArea, Position: math3d.Vec3{X: -1.2, Z: 1.5}, Direction: math3d.Vec3{Z: -1}, Width: 1.5, Height: 1.5, Color: math3d.Vec3One(), Intensity: 4}},
		}
		mean := func(o CameraRenderOptions) (diffuse, glossy float64) {
			o.Width, o.Height, o.Samples, o.Passes = 8, 8, 1500, PassDiffuse|PassGlossy
			img := renderPaths(t, scene, floorCamera(), o)
			for i := range img.Pix {
				diffuse += float64(luminance(lobeLight(&img.Passes.Diffuse, i))) / 64
				glossy += float64(luminance(lobeLight(&img.Passes.Glossy, i))) / 64
			}
			return diffuse, glossy
		}
		d, g := mean(CameraRenderOptions{Bounces: 1})
		wantD, wantG := mean(CameraRenderOptions{DirectOnly: true, Seed: 2})
		t.Logf("%s: diffuse %.4f of %.4f, glossy %.4f of %.4f", name, d, wantD, g, wantG)
		if !(wantD > 0.05 && wantG > 0.005) || !(math.Abs(d/wantD-1) <= 0.02) || !(math.Abs(g/wantG-1) <= 0.04) {
			t.Errorf("%s: diffuse %v glossy %v, want %v %v", name, d, g, wantD, wantG)
		}
	}
}

// TestIndirectPasses checks where light goes by how often it scattered: a mirror's view of a lamp is direct glossy light, its view of a lit wall indirect, a caustic on a floor indirect diffuse light, and a lamp behind glass direct light transmitted, once it is out of the glass indirect.
func TestIndirectPasses(t *testing.T) {
	// Black metal, or the lamp would reflect what the mirror sends back.
	lamp := Material{Emissive: math3d.Vec3One(), Metallic: 1}
	mirror := StaticMesh{Object: "mirror", Mesh: cameraQuad(4), Material: Material{BaseColor: math3d.Vec3One(), Metallic: 1}}
	behind := func(m Material) StaticMesh {
		return StaticMesh{Object: "wall", Mesh: cameraQuad(20), World: math3d.Translate(math3d.Vec3{Z: 8}).Mul(math3d.RotateX(math.Pi)), Material: m}
	}
	o := CameraRenderOptions{Width: 4, Height: 4, Samples: 16, Passes: PassLight}
	p := renderPaths(t, &Scene{Meshes: []StaticMesh{mirror, behind(lamp)}}, frontCamera(), o).Passes
	if d, i := meanLuminance(&CameraImage{Pix: p.Glossy.Direct}), meanLuminance(&CameraImage{Pix: p.Glossy.Indirect}); !(d > 0.9) || !(i <= 0.01) {
		t.Errorf("a lamp in a mirror gives direct %v and indirect %v glossy light", d, i)
	}
	lit := &Scene{Meshes: []StaticMesh{mirror, behind(matteWhite)}, Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: 1, Z: 1}.Norm(), Color: math3d.Vec3One(), Intensity: 3}}}
	p = renderPaths(t, lit, frontCamera(), o).Passes
	if d, i := meanLuminance(&CameraImage{Pix: p.Glossy.Direct}), meanLuminance(&CameraImage{Pix: p.Glossy.Indirect}); d != 0 || !(i > 0.3) {
		t.Errorf("a lit wall in a mirror gives direct %v and indirect %v glossy light", d, i)
	}
	pane := StaticMesh{Object: "pane", Mesh: closedBoxMesh(8, 8, 0.05), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}}
	p = renderPaths(t, &Scene{Meshes: []StaticMesh{pane, {Object: "lamp", Mesh: cameraQuad(20), Material: lamp}}}, frontCamera(), o).Passes
	if d, i := meanLuminance(&CameraImage{Pix: p.Transmission.Direct}), meanLuminance(&CameraImage{Pix: p.Transmission.Indirect}); d != 0 || !(i > 0.8) {
		t.Errorf("a lamp behind a pane gives direct %v and indirect %v transmitted light", d, i)
	}
	for _, c := range passCases(t) {
		if c.name != "caustics" {
			continue
		}
		indirect := func(caustics *CausticsOptions) float64 {
			o := allPasses(c)
			o.Bounces, o.Caustics = 1, caustics
			return meanLuminance(&CameraImage{Pix: renderPaths(t, c.scene, c.cam, o).Passes.Diffuse.Indirect})
		}
		if with, without := indirect(c.opts.Caustics), indirect(nil); !(with > without) {
			t.Errorf("photon caustics leave the indirect diffuse light at %v, without them %v", with, without)
		}
	}
}

// TestDataPassesDescribeFirstSurface looks through a cutout and an additive card at a textured quad that leaves the edges of the view to the sky.
func TestDataPassesDescribeFirstSurface(t *testing.T) {
	red, blue := color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}
	scene := &Scene{
		Meshes: []StaticMesh{
			{Object: "poster", Part: 2, Mesh: cameraQuad(0.5), Material: Material{BaseColor: math3d.Vec3One(), BaseColorTexture: halvesImage(red, blue), Samplers: TextureSamplers{BaseColor: &render3d.SamplerOptions{MagFilter: gpu.FilterNearest}}}, material: 7},
			{Object: "cutout", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: Material{BaseColor: math3d.Vec3One(), AlphaMode: render3d.AlphaMask, AlphaCutoff: 0.5, Alpha: 0.1}},
			{Object: "glow", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 2}), Material: Material{BaseColor: math3d.Vec3One(), Unlit: true, AlphaMode: render3d.AlphaBlend, Alpha: 0.5, Blend: scenemodel.MaterialBlendAdd}},
			{Object: "poster", Part: 3, Mesh: cameraQuad(0.1), World: math3d.Translate(math3d.Vec3{X: 50}), Material: matteWhite, material: 7},
		},
		Sky: Sky{Enabled: true, SolidColor: math3d.Vec3One()},
	}
	// The view is 2 units wide and 0.5 to a quarter of it, so the poster covers columns 4 to 11 of 16.
	img := renderPaths(t, scene, frontCamera(), CameraRenderOptions{Width: 16, Height: 16, Samples: 32, Passes: PassData})
	p := img.Passes
	if want := []string{"poster", "cutout", "glow"}; !slices.Equal(p.Objects, want) {
		t.Fatalf("objects %q, want %q", p.Objects, want)
	}
	if want := []CameraPassMaterial{{"poster", 2}, {"cutout", 0}, {"glow", 0}}; !slices.Equal(p.Materials, want) {
		t.Fatalf("materials %v, want %v", p.Materials, want)
	}
	at := func(x, y int) int { return y*16 + x }
	if i := at(1, 8); p.Coverage[i] != 0 || !math.IsInf(float64(p.Depth[i]), 1) || p.ObjectIndex[i] != -1 || p.MaterialIndex[i] != -1 || p.Normal[i] != (math3d.Vec3{}) || p.Albedo[i] != (math3d.Vec3{}) {
		t.Fatalf("sky pixel has coverage %v depth %v object %v material %v", p.Coverage[i], p.Depth[i], p.ObjectIndex[i], p.MaterialIndex[i])
	}
	for x, want := range map[int]math3d.Vec3{5: {X: 1}, 10: {Z: 1}} {
		i := at(x, 6)
		// A pixel's mean over 32 samples strays from its center by about 0.29 / sqrt(32) pixels; allow four times that.
		const tol = 4 * 0.051 / 8
		center := math3d.Vec3{X: (float32(x)+0.5)/8 - 1, Y: 1 - 6.5/8}
		if p.Coverage[i] != 1 || p.ObjectIndex[i] != 0 || p.MaterialIndex[i] != 0 || !(math.Abs(float64(p.Depth[i]-5)) <= 1e-4) || !(p.Normal[i].Sub(math3d.Vec3{Z: 1}).Len() <= 1e-5) || !(p.Albedo[i].Sub(want).Len() <= 1e-5) {
			t.Errorf("pixel %d: coverage %v object %v material %v depth %v normal %v albedo %v", x, p.Coverage[i], p.ObjectIndex[i], p.MaterialIndex[i], p.Depth[i], p.Normal[i], p.Albedo[i])
		}
		if !(p.Position[i].Sub(center).Len() <= 2*tol) || !(math.Abs(float64(p.UV[i].X-(center.X+0.5))) <= tol) || !(math.Abs(float64(p.UV[i].Y-(center.Y+0.5))) <= tol) {
			t.Errorf("pixel %d: position %v uv %v, want about %v", x, p.Position[i], p.UV[i], center)
		}
	}
}

// TestDataPassesAtEdges renders the edge of a quad that covers part of a pixel column: the data must be that of the quad alone, with the share of the pixel it covers beside it.
func TestDataPassesAtEdges(t *testing.T) {
	scene := &Scene{Meshes: []StaticMesh{
		{Object: "quad", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: -0.9, Z: 1}), Material: matteWhite},
	}}
	img := renderPaths(t, scene, frontCamera(), CameraRenderOptions{Width: 4, Height: 4, Samples: 256, Passes: PassDepth | PassNormal | PassObjectIndex})
	p := img.Passes
	// The quad ends at x = 0.1, a fifth into the third column.
	if i := 1*4 + 2; !(math.Abs(float64(p.Coverage[i])-0.2) <= 0.1) || !(math.Abs(float64(p.Depth[i]-4)) <= 1e-4) || !(p.Normal[i].Sub(math3d.Vec3{Z: 1}).Len() <= 1e-5) || p.ObjectIndex[i] != 0 {
		t.Fatalf("edge pixel has coverage %v depth %v normal %v object %v", p.Coverage[i], p.Depth[i], p.Normal[i], p.ObjectIndex[i])
	}
	if got := mostSeen([]idCount{{4, 2}, {3, 5}, {1, 5}, {0, 1}}); got != 1 {
		t.Fatalf("mostSeen = %d, want the smaller of the two most frequent ids", got)
	}
}

// TestDepthAndNormalPassesMatchRasterizer renders a sphere before a tilted wall and a floor with render3d's G-buffer pass and with RenderCamera, and compares depth and normal away from edges, for a perspective and an orthographic camera.
func TestDepthAndNormalPassesMatchRasterizer(t *testing.T) {
	const w, h = 96, 72
	scene := &Scene{Meshes: []StaticMesh{
		{Object: "ball", Mesh: smoothUVSphere(0.8, 48, 32), World: math3d.Translate(math3d.Vec3{X: 0.3, Y: 0.2, Z: 0.4}), Material: matteWhite},
		{Object: "wall", Mesh: cameraQuad(6), World: math3d.Translate(math3d.Vec3{Z: -1.5}).Mul(math3d.RotateY(0.5)), Material: matteWhite},
		{Object: "floor", Mesh: cameraQuad(6), World: math3d.Translate(math3d.Vec3{Y: -0.9}).Mul(math3d.RotateX(-math.Pi / 2)), Material: matteWhite},
	}}
	perspective := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.4, Y: 0.8, Z: 4}, math3d.DegToRad(50), float32(w)/h, 0.1, 40)
	perspective.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	orthographic := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0.4, Y: 3, Z: 4}, 3, float32(w)/h, 0.1, 40)
	orthographic.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	for name, cam := range map[string]*scene3d.Camera{"perspective": perspective, "orthographic": orthographic} {
		depth, normal := rasterDepthNormal(t, scene, cam, w, h)
		p := renderPaths(t, scene, cam, CameraRenderOptions{Width: w, Height: h, Samples: 64, DirectOnly: true, Passes: PassDepth | PassNormal | PassObjectIndex}).Passes
		var compared [3]int
		for y := 1; y < h-1; y++ {
			for x := 1; x < w-1; x++ {
				i := y*w + x
				smooth := !math.IsInf(float64(depth[i]), 1) && p.Coverage[i] == 1
				for _, j := range [4]int{i - 1, i + 1, i - w, i + w} {
					smooth = smooth && math.Abs(float64(depth[j]-depth[i])) < 0.1 && normal[j].Dot(normal[i]) > 0.985
				}
				if !smooth {
					continue
				}
				compared[p.ObjectIndex[i]]++
				if d := math.Abs(float64(p.Depth[i] - depth[i])); !(d <= 0.02) {
					t.Fatalf("%s: depth of pixel (%d, %d) is %v, rasterized %v", name, x, y, p.Depth[i], depth[i])
				}
				if d := p.Normal[i].Sub(normal[i]).Len(); !(d <= 0.03) {
					t.Fatalf("%s: normal of pixel (%d, %d) is %v, rasterized %v", name, x, y, p.Normal[i], normal[i])
				}
			}
		}
		t.Logf("%s: compared %v pixels of ball, wall and floor", name, compared)
		if min(compared[0], compared[1], compared[2]) < 200 {
			t.Errorf("%s: compared too few pixels: %v", name, compared)
		}
	}
}

// rasterDepthNormal draws scene with render3d's depth and normal G-buffer pass on the software GPU and returns the depth along the camera's axis, +Inf for none, and the world-space normal of each pixel.
func rasterDepthNormal(t *testing.T, scene *Scene, cam *scene3d.Camera, w, h int) ([]float32, []math3d.Vec3) {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	camera, err := render3d.NewCameraBuffer(nil, dev)
	check(err)
	defer camera.Close()
	palette, err := render3d.NewStaticMaterialPalette(nil, dev, []render3d.StaticPaletteSlot{{Material: render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Alpha: 1, Roughness: 1}}}, false)
	check(err)
	defer palette.Close()
	target, err := render3d.NewAnimeGBufferTarget(nil, dev, render3d.AnimeGBufferTargetOptions{Width: uint32(w), Height: uint32(h), DepthFormat: gpu.FormatDepth32Float})
	check(err)
	defer target.Close()
	pipe, err := render3d.NewAnimeStaticGBufferPipeline(nil, dev, 1, 0, render3d.AnimeStaticGBufferPipelineOptions{
		Layouts: []*gpu.BindGroupLayout{render3d.CameraGroup: camera.Layout(), 1: palette.Layout()}, CullMode: gpu.CullNone, DepthFormat: target.DepthFormat(),
	})
	check(err)
	defer pipe.Close()
	var sources []render3d.StaticBatchSource
	for i := range scene.Meshes {
		sources = append(sources, render3d.StaticBatchSource{Mesh: scene.Meshes[i].Mesh, World: scene.Meshes[i].World, Textures: render3d.UnboundStaticTextureKey()})
	}
	batch, err := render3d.BuildStaticMegaBatch(nil, dev, sources, render3d.StaticMegaBatchOptions{CellX: 64, CellZ: 64})
	check(err)
	defer batch.Close()
	camera.WriteCamera(cam)
	enc := dev.BeginEncoder()
	pass := target.BeginPass(enc)
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camera.BindGroup())
	palette.Bind(pass, 1)
	visible := batch.FilterVisible(render3d.StaticCullParams{ViewProj: cam.ViewProj(), Eye: cam.Pos}, nil)
	draws := batch.Draws()
	var vb, ib *gpu.Buffer
	for _, i := range visible.DrawsFor(render3d.StaticPipeOpaque) {
		draws[i].Draw(pass, &vb, &ib)
	}
	pass.End()
	dev.Submit(enc.Finish())
	check(sr.LastError())
	read := func(tex *gpu.Texture) (out []byte) {
		t.Helper()
		dev.ReadTexture(tex, gpu.TextureRegion{Width: uint32(w), Height: uint32(h)}, func(data []byte, err error) {
			check(err)
			out = slices.Clone(data)
		})
		if len(out) != w*h*4 {
			t.Fatalf("read %d bytes, want %d", len(out), w*h*4)
		}
		return out
	}
	z, rgba := read(target.DepthTexture()), read(target.ColorTexture())
	inv, ok := cam.ViewProj().Inverse()
	if !ok {
		t.Fatal("camera is not invertible")
	}
	depth, normal := make([]float32, w*h), make([]math3d.Vec3, w*h)
	for i := range depth {
		if rgba[4*i+3] == 0 {
			depth[i] = float32(math.Inf(1))
			continue
		}
		ndc := math3d.Vec3{X: 2*(float32(i%w)+0.5)/float32(w) - 1, Y: 1 - 2*(float32(i/w)+0.5)/float32(h), Z: math.Float32frombits(binary.LittleEndian.Uint32(z[4*i:]))}
		depth[i] = inv.TransformPoint(ndc).Sub(cam.Pos).Dot(cam.Forward())
		unpack := func(b byte) float32 { return float32(b)/255*2 - 1 }
		normal[i] = math3d.Vec3{X: unpack(rgba[4*i]), Y: unpack(rgba[4*i+1]), Z: unpack(rgba[4*i+2])}.Norm()
	}
	return depth, normal
}

// TestPassesOnGPU traces rays on the GPU, and lights surfaces there too for data passes: the passes must leave the image alone and add up to it as on the CPU.
func TestPassesOnGPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	for _, c := range passCases(t) {
		if !slices.Contains([]string{"corner", "mapped", "ray flags"}, c.name) {
			continue
		}
		c.opts.Hardware = hw
		for _, shadows := range []bool{false, true} {
			c.opts.HardwareShadows = shadows
			plain := renderPaths(t, c.scene, c.cam, c.opts)
			img := renderPaths(t, c.scene, c.cam, allPasses(c))
			assertImagesBitIdentical(t, plain, img)
			assertPassesAddUp(t, img)
		}
		c.opts.HardwareShading = true
		plain := renderPaths(t, c.scene, c.cam, c.opts)
		c.opts.Passes = PassData
		img := renderPaths(t, c.scene, c.cam, c.opts)
		assertImagesBitIdentical(t, plain, img)
		c.opts.Hardware, c.opts.HardwareShadows, c.opts.HardwareShading = nil, false, false
		want := meanCoverage(renderPaths(t, c.scene, c.cam, c.opts).Passes)
		if got := meanCoverage(img.Passes); !(got > 0) || !(math.Abs(got-want) <= 0.01) {
			t.Errorf("%s: coverage with GPU shading is %v, on the CPU %v", c.name, got, want)
		}
	}
}

// TestPassesOnRayQuery traces rays through a ray-query device, whose lanes interleave pixels: every lane must record its own pixels, so the passes add up to the image instead of staying empty.
func TestPassesOnRayQuery(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	if !sr.Device().SupportsRayQuery() || !sr.Device().SupportsCompute() {
		t.Skip("software renderer lacks ray queries")
	}
	c := passCases(t)[0]
	c.opts.Width, c.opts.Height, c.opts.Samples = 12, 9, 2
	c.opts.GPUDevice, c.opts.GPUWaiter = sr.Device(), sr
	c.opts.Passes = PassDepth // Without any pass the device traces and shades whole paths of its own.
	plain := renderPaths(t, c.scene, c.cam, c.opts)
	img := renderPaths(t, c.scene, c.cam, allPasses(c))
	assertImagesBitIdentical(t, plain, img)
	assertPassesAddUp(t, img)
	if meanCoverage(img.Passes) == 0 {
		t.Fatal("no pixel recorded its coverage")
	}
}

func meanCoverage(p *CameraPassImages) float64 {
	var sum float64
	for _, c := range p.Coverage {
		sum += float64(c) / float64(len(p.Coverage))
	}
	return sum
}

// TestTransmissionPassHoldsRefractionsAlone lights a pane from behind by the sky: what a refraction brings is transmitted light, with DirectOnly too, and what subsurface scattering brings through is diffuse, even in a direction a glossy lobe sampled.
func TestTransmissionPassHoldsRefractionsAlone(t *testing.T) {
	sky := Sky{Enabled: true, SolidColor: math3d.Vec3One(), Intensity: 1}
	for name, tc := range map[string]struct {
		m         Material
		transmits bool
	}{
		"glass": {m: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5, Roughness: 0.2}, transmits: true},
		"leaf":  {m: Material{BaseColor: math3d.Vec3{X: 0.4, Y: 0.8, Z: 0.2}, Roughness: 0.9, DoubleSided: true, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{0.5, 1, 0.3}, Radius: 1}}},
	} {
		for _, directOnly := range []bool{false, true} {
			scene := &Scene{Meshes: []StaticMesh{{Object: "pane", Mesh: cameraQuad(4), Material: tc.m}}, Sky: sky}
			img := renderPaths(t, scene, floorCamera(), CameraRenderOptions{Width: 8, Height: 8, Samples: 64, DirectOnly: directOnly, Passes: PassLight})
			var transmitted, diffuse float64
			for i := range img.Pix {
				transmitted += float64(luminance(lobeLight(&img.Passes.Transmission, i))) / 64
				diffuse += float64(luminance(lobeLight(&img.Passes.Diffuse, i))) / 64
			}
			if tc.transmits && !(transmitted > 0.5) || !tc.transmits && (transmitted != 0 || !(diffuse > 0.1)) {
				t.Errorf("%s, DirectOnly %v: transmitted %v, diffuse %v", name, directOnly, transmitted, diffuse)
			}
		}
	}
}

// TestLobePassesInsideSolids checks the lobes of paths that start with a random walk or inside a solid: a walk under a ball adds diffuse light and leaves the glossy light of the ball without it, and what a camera inside a glass ball sees of the sky is transmitted.
func TestLobePassesInsideSolids(t *testing.T) {
	sky := Sky{Enabled: true, SolidColor: math3d.Vec3One(), Intensity: 1}
	render := func(m Material, cam *scene3d.Camera, o CameraRenderOptions) (diffuse, glossy, transmitted float64) {
		scene := &Scene{Meshes: []StaticMesh{{Object: "ball", Mesh: smoothUVSphere(1, 24, 16), Material: m}}, Sky: sky}
		o.Width, o.Height, o.Samples, o.Passes = 8, 8, 256, PassLight
		p := renderPaths(t, scene, cam, o).Passes
		for i := range p.Emission {
			diffuse += float64(luminance(lobeLight(&p.Diffuse, i))) / 64
			glossy += float64(luminance(lobeLight(&p.Glossy, i))) / 64
			transmitted += float64(luminance(lobeLight(&p.Transmission, i))) / 64
		}
		return diffuse, glossy, transmitted
	}
	wax := Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5}, Roughness: 0.4, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 0.6, 0.4}, Radius: 0.1}}
	hard := wax
	hard.Subsurface = render3d.SubsurfaceFeature{}
	for _, directOnly := range []bool{false, true} {
		o := CameraRenderOptions{DirectOnly: directOnly, RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}}
		if !directOnly {
			o.Bounces = 1
		}
		d, g, _ := render(wax, frontCamera(), o)
		_, want, _ := render(hard, frontCamera(), o)
		t.Logf("DirectOnly %v: diffuse %.4f, glossy %.4f of %.4f", directOnly, d, g, want)
		if !(d > 0.2) || !(want > 0.01) || !(math.Abs(g/want-1) <= 0.15) {
			t.Errorf("DirectOnly %v: a random walk leaves diffuse light %v and glossy light %v, without it %v", directOnly, d, g, want)
		}
	}
	inside := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(40), 1, 0.01, 50)
	d, g, tr := render(Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}, inside, CameraRenderOptions{Bounces: 4})
	if d != 0 || !(tr > 0.9) || !(g < 0.1) {
		t.Errorf("from inside glass: diffuse %v, glossy %v, transmitted %v", d, g, tr)
	}
}
