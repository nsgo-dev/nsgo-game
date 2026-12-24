package scenemodel_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

func unitBoxGLTFPrimitive() gltf.Primitive {
	v3 := func(x, y, z float32) math3d.Vec3 { return math3d.Vec3{X: x, Y: y, Z: z} }
	const h = 0.5
	type face struct {
		n math3d.Vec3
		p [4]math3d.Vec3
	}
	faces := []face{
		{v3(0, 1, 0), [4]math3d.Vec3{v3(-h, h, -h), v3(-h, h, h), v3(h, h, h), v3(h, h, -h)}},
		{v3(0, -1, 0), [4]math3d.Vec3{v3(-h, -h, h), v3(-h, -h, -h), v3(h, -h, -h), v3(h, -h, h)}},
		{v3(0, 0, 1), [4]math3d.Vec3{v3(-h, -h, h), v3(h, -h, h), v3(h, h, h), v3(-h, h, h)}},
		{v3(0, 0, -1), [4]math3d.Vec3{v3(h, -h, -h), v3(-h, -h, -h), v3(-h, h, -h), v3(h, h, -h)}},
		{v3(1, 0, 0), [4]math3d.Vec3{v3(h, -h, h), v3(h, -h, -h), v3(h, h, -h), v3(h, h, h)}},
		{v3(-1, 0, 0), [4]math3d.Vec3{v3(-h, -h, -h), v3(-h, -h, h), v3(-h, h, h), v3(-h, h, -h)}},
	}
	var pos, nrm []math3d.Vec3
	var idx []uint32
	for _, f := range faces {
		base := uint32(len(pos))
		pos = append(pos, f.p[:]...)
		nrm = append(nrm, f.n, f.n, f.n, f.n)
		idx = append(idx, base, base+1, base+2, base, base+2, base+3)
	}
	return gltf.Primitive{
		Mode:      gltf.ModeTriangles,
		Material:  0,
		Positions: pos,
		Normals:   nrm,
		Indices:   idx,
	}
}

// nodeMasksHierarchyModel returns a glTF model with:
//   - Root (no mesh) -> Arm (mesh) -> Hand (mesh) -> Finger (mesh)
//   - Root -> Leg (mesh)
//   - Root -> InstancedProp (mesh + EXT_mesh_gpu_instancing)
func nodeMasksHierarchyModel() *gltf.Document {
	prim := unitBoxGLTFPrimitive()
	mat := gltf.Material{
		Name:            "White",
		BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		RoughnessFactor: 0.9,
	}
	idScale := math3d.Vec3One()
	idRot := math3d.QuatIdentity()
	return &gltf.Document{
		Scene:     0,
		Scenes:    []gltf.Scene{{Roots: []int{0}}},
		Materials: []gltf.Material{mat},
		Meshes:    []gltf.Mesh{{Name: "Box", Primitives: []gltf.Primitive{prim}}},
		Nodes: []gltf.Node{
			{Name: "Root", Mesh: -1, Skin: -1, Parent: -1, Children: []int{1, 4, 5}, Scale: idScale, Rotation: idRot},
			{Name: "Arm", Mesh: 0, Skin: -1, Parent: 0, Children: []int{2}, Scale: idScale, Rotation: idRot},
			{Name: "Hand", Mesh: 0, Skin: -1, Parent: 1, Children: []int{3}, Scale: idScale, Rotation: idRot},
			{Name: "Finger", Mesh: 0, Skin: -1, Parent: 2, Scale: idScale, Rotation: idRot},
			{Name: "Leg", Mesh: 0, Skin: -1, Parent: 0, Scale: idScale, Rotation: idRot},
			{
				Name:     "InstancedProp",
				Mesh:     0,
				Skin:     -1,
				Parent:   0,
				Scale:    idScale,
				Rotation: idRot,
				Instances: &gltf.NodeInstances{
					Translations: []math3d.Vec3{{X: 0}, {X: 2}},
				},
			},
		},
	}
}

func TestNodeMasksBuildAndInheritance(t *testing.T) {
	models := &mapModelResolver{models: map[string]*gltf.Document{
		"models/rig.glb": nodeMasksHierarchyModel(),
	}}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:     "hero",
				Model:  "models/rig.glb",
				Layers: 1,
				NodeMasks: map[string]sceneformat.NodeMasksDoc{
					"Arm":           {LightMask: sceneformat.Uint32(2), ShadowMask: sceneformat.Uint32(4)},
					"Hand":          {ShadowMask: sceneformat.Uint32(8)},
					"InstancedProp": {LightMask: sceneformat.Uint32(16), ShadowMask: sceneformat.Uint32(32)},
				},
			}},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), models)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	byNode := map[string]*scenemodel.Drawable{}
	for _, d := range built.Drawables {
		byNode[d.Node.Name] = d
	}

	want := map[string][3]uint32{
		// nodeName: {cameraLayer, effectiveLightLayer, effectiveShadowLayer}
		"Arm":           {1, 2, 4},
		"Hand":          {1, 2, 8}, // inherits LightMask=2 from Arm, overrides ShadowMask=8
		"Finger":        {1, 2, 8}, // inherits both from Hand/Arm
		"Leg":           {1, 1, 1}, // falls back to object's Layers=1
		"InstancedProp": {1, 16, 32},
	}
	for name, exp := range want {
		d, ok := byNode[name]
		if !ok {
			t.Fatalf("missing drawable for node %q", name)
		}
		if d.Node.Layer != exp[0] {
			t.Errorf("%s: Node.Layer = %d, want %d", name, d.Node.Layer, exp[0])
		}
		if got := d.EffectiveLightLayer(); got != exp[1] {
			t.Errorf("%s: EffectiveLightLayer = %d, want %d", name, got, exp[1])
		}
		if got := d.EffectiveShadowLayer(); got != exp[2] {
			t.Errorf("%s: EffectiveShadowLayer = %d, want %d", name, got, exp[2])
		}
	}

	// Verify AppendDrawItems propagates LightMask and ShadowMask to DrawItem.
	items := built.AppendDrawItems(nil)
	var armItem, handItem, legItem *render3d.DrawItem
	for i := range items {
		di := int(items[i].ID>>32) - 1
		switch built.Drawables[di].Node.Name {
		case "Arm":
			armItem = &items[i]
		case "Hand":
			handItem = &items[i]
		case "Leg":
			legItem = &items[i]
		}
	}
	if armItem == nil || armItem.EffectiveLightLayer() != 2 || armItem.EffectiveShadowLayer() != 4 {
		t.Fatalf("Arm DrawItem masks = (%+v), want light=2 shadow=4", armItem)
	}
	if handItem == nil || handItem.EffectiveLightLayer() != 2 || handItem.EffectiveShadowLayer() != 8 {
		t.Fatalf("Hand DrawItem masks = (%+v), want light=2 shadow=8", handItem)
	}
	if legItem == nil || legItem.EffectiveLightLayer() != 1 || legItem.EffectiveShadowLayer() != 1 {
		t.Fatalf("Leg DrawItem masks = (%+v), want light=1 shadow=1", legItem)
	}

	// ModelNode selection inherits masks from ancestors above ModelNode in the glTF tree.
	subDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:        "hand_only",
				Model:     "models/rig.glb",
				ModelNode: "Hand",
				Layers:    1,
				NodeMasks: map[string]sceneformat.NodeMasksDoc{
					"Arm":  {LightMask: sceneformat.Uint32(2), ShadowMask: sceneformat.Uint32(4)},
					"Hand": {ShadowMask: sceneformat.Uint32(8)},
				},
			}},
		}},
	}
	subBuilt, err := scenemodel.Build(subDoc, scene3d.NewScene().Root(), models)
	if err != nil {
		t.Fatalf("Build modelNode: %v", err)
	}
	for _, d := range subBuilt.Drawables {
		if d.EffectiveLightLayer() != 2 || d.EffectiveShadowLayer() != 8 {
			t.Errorf("modelNode drawable %q masks = (light=%d, shadow=%d), want (2, 8)", d.Node.Name, d.EffectiveLightLayer(), d.EffectiveShadowLayer())
		}
	}

	// Unknown node name in nodeMasks returns a FieldError.
	badDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "hero",
				Model: "models/rig.glb",
				NodeMasks: map[string]sceneformat.NodeMasksDoc{
					"NoSuchNode": {LightMask: sceneformat.Uint32(2)},
				},
			}},
		}},
	}
	_, err = scenemodel.Build(badDoc, scene3d.NewScene().Root(), models)
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("Build unknown node error = %v, want *sceneformat.FieldError", err)
	}
	if wantPath := []string{"layers", "0", "objects", "0", "nodeMasks", "NoSuchNode"}; !slices.Equal(fe.Path, wantPath) {
		t.Fatalf("FieldError.Path = %q, want %q", fe.Path, wantPath)
	}
	if !strings.Contains(err.Error(), `has no node "NoSuchNode"`) {
		t.Fatalf("error = %v, want missing node message", err)
	}
}

// animatedTwoBoxModel builds a single glTF model with two mesh nodes (LeftBox at x=-1.5, y=2
// and RightBox at x=+1.5, y=2) plus a translation animation that moves LeftBox from z=0 to z=1.5 over 1s.
func animatedTwoBoxModel() *gltf.Document {
	prim := unitBoxGLTFPrimitive()
	mat := gltf.Material{
		Name:            "White",
		BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		RoughnessFactor: 0.9,
	}
	idScale := math3d.Vec3One()
	idRot := math3d.QuatIdentity()
	return &gltf.Document{
		Scene:     0,
		Scenes:    []gltf.Scene{{Roots: []int{0}}},
		Materials: []gltf.Material{mat},
		Meshes:    []gltf.Mesh{{Name: "Box", Primitives: []gltf.Primitive{prim}}},
		Nodes: []gltf.Node{
			{Name: "Root", Mesh: -1, Skin: -1, Parent: -1, Children: []int{1, 2}, Scale: idScale, Rotation: idRot},
			{Name: "LeftBox", Mesh: 0, Skin: -1, Parent: 0, Translation: math3d.Vec3{X: -1.5, Y: 2, Z: 0}, Scale: idScale, Rotation: idRot},
			{Name: "RightBox", Mesh: 0, Skin: -1, Parent: 0, Translation: math3d.Vec3{X: 1.5, Y: 2, Z: 0}, Scale: idScale, Rotation: idRot},
		},
		Animations: []gltf.Animation{{
			Name:     "SlideLeft",
			Duration: 1,
			Channels: []gltf.AnimationChannel{{
				TargetNode:    1,
				Path:          gltf.PathTranslation,
				Interpolation: gltf.InterpolationLinear,
				Times:         []float32{0, 1},
				Values:        []float32{-1.5, 2, 0, -1.5, 2, 1.5},
				Stride:        3,
			}},
		}},
	}
}

func TestSceneModelNodeMasksLightingShadowAndAnimation(t *testing.T) {
	// Single animated model object "duo" with two nodes:
	//   - LeftBox  (-1.5, 2, 0): lightMask=2, shadowMask=4
	//   - RightBox (+1.5, 2, 0): lightMask=4, shadowMask=2
	// Lights shining straight down (-Y):
	//   - red_sun:  #ff2020, intensity 4, shadows: true, lightMask: 3 (layers 1|2 -> floor + LeftBox), shadowMask: 4 (only LeftBox casts shadow)
	//   - blue_sun: #2040ff, intensity 4, shadows: false, lightMask: 4 (layer 4 -> RightBox only)
	const yamlSrc = `version: 4
name: node_masks_render
environment:
  ambientColor: "#101010"
  ambientIntensity: 1
layers:
  - name: world
    objects:
      - id: red_sun
        rotX: -1.5707963
        light:
          kind: directional
          color: "#ff2020"
          intensity: 4
          shadows: true
          lightMask: 3
          shadowMask: 4
      - id: blue_sun
        rotX: -1.5707963
        light:
          kind: directional
          color: "#2040ff"
          intensity: 4
          lightMask: 4
      - id: floor
        mesh: box
        y: -0.25
        scaleX: 10
        scaleY: 0.5
        scaleZ: 10
        layers: 1
      - id: duo
        model: models/duo.glb
        layers: 1
        nodeMasks:
          LeftBox:
            lightMask: 2
            shadowMask: 4
          RightBox:
            lightMask: 4
            shadowMask: 2
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	models := &mapModelResolver{models: map[string]*gltf.Document{
		"models/duo.glb": animatedTwoBoxModel(),
	}}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, models)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	const w, h = 96, 96
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "node_masks"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	proj := func(cam *scene3d.Camera, p math3d.Vec3) (int, int) {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		return int((clip.X/clip.W + 1) * 0.5 * w), int((1 - clip.Y/clip.W) * 0.5 * h)
	}

	// 1. Check shadows on the floor from y=1.2 (below the floating boxes).
	floorCam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 1.2}, 6, 1, 0.1, 10)
	floorCam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	imgFloor := renderSceneWithShadows(t, r, sr, floorCam)

	lx, ly := proj(floorCam, math3d.Vec3{X: -1.5, Y: 0, Z: 0})
	rx, ry := proj(floorCam, math3d.Vec3{X: 1.5, Y: 0, Z: 0})
	underLeft := imgFloor.RGBAAt(lx, ly)
	underRight := imgFloor.RGBAAt(rx, ry)
	if underRight.R < 140 {
		t.Fatalf("floor under RightBox (shadowMask=2, excluded by red_sun shadowMask=4) = %v, want bright red lit floor", underRight)
	}
	if underLeft.R >= underRight.R-60 {
		t.Fatalf("floor under LeftBox (shadowMask=4, matched by red_sun shadowMask=4) = %v (vs lit %v), want dark shadow", underLeft, underRight)
	}

	// 2. Check per-node direct lighting from y=8 (above both boxes).
	highCam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 8}, 6, 1, 0.1, 20)
	highCam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	imgHigh := renderSceneWithShadows(t, r, sr, highCam)

	blx, bly := proj(highCam, math3d.Vec3{X: -1.5, Y: 2.5, Z: 0})
	brx, bry := proj(highCam, math3d.Vec3{X: 1.5, Y: 2.5, Z: 0})
	leftColor := imgHigh.RGBAAt(blx, bly)
	rightColor := imgHigh.RGBAAt(brx, bry)
	if leftColor.R < 140 || leftColor.R <= leftColor.B+80 {
		t.Fatalf("LeftBox color = %v, want bright red from red_sun (lightMask=2)", leftColor)
	}
	if rightColor.B < 140 || rightColor.B <= rightColor.R+80 {
		t.Fatalf("RightBox color = %v, want bright blue from blue_sun (lightMask=4)", rightColor)
	}

	// 3. Play the single model's animation and verify LeftBox moves along +Z while keeping its lighting & shadow masks.
	model := built.Models["duo"]
	if model == nil {
		t.Fatal("built.Models[\"duo\"] is nil")
	}
	player, err := anim3d.NewPlayer(model.Doc)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	player.SetLoop(false)
	player.Seek(time.Second)
	player.ApplyToNodes(model.Nodes)

	leftNode := model.Nodes[1]
	if got := leftNode.WorldMatrix().TransformPoint(math3d.Vec3Zero()); !(got.Z >= 1.4) {
		t.Fatalf("animated LeftBox world position = %v, want Z ~= 1.5", got)
	}

	// Re-render floor: the shadow moved with LeftBox from (-1.5, 0, 0) to (-1.5, 0, 1.5).
	imgFloorAnim := renderSceneWithShadows(t, r, sr, floorCam)
	oldX, oldY := proj(floorCam, math3d.Vec3{X: -1.5, Y: 0, Z: 0})
	newX, newY := proj(floorCam, math3d.Vec3{X: -1.5, Y: 0, Z: 1.5})
	underOld := imgFloorAnim.RGBAAt(oldX, oldY)
	underNew := imgFloorAnim.RGBAAt(newX, newY)
	if underOld.R < 140 {
		t.Fatalf("floor at old LeftBox position after animation = %v, want bright red lit floor", underOld)
	}
	if underNew.R >= underOld.R-60 {
		t.Fatalf("floor under animated LeftBox at Z=1.5 = %v (vs lit %v), want dark shadow", underNew, underOld)
	}
}
