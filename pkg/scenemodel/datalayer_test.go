package scenemodel_test

import (
	"errors"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

const dataLayerTownYAML = `version: 4
dataLayers:
  - name: destroyed
    state: unloaded
  - name: night
  - name: quest
    state: loaded
  - name: guides
    editorOnly: true
layers:
  - name: town
    objects:
      - id: hall
        mesh: box
        children:
          - id: hall_lamp
            dataLayers: [night]
            mesh: sphere
            light: {kind: point}
      - id: rubble
        dataLayers: [destroyed]
        x: 4
        csg: {op: union, collision: true}
        children:
          - id: rubble_a
            csg: {shape: box, size: [1, 1, 1]}
          - id: rubble_b
            x: 1
            csg: {shape: box, size: [1, 1, 1]}
      - id: debris
        dataLayers: [destroyed]
        mesh: box
        x: -4
        components:
          body3d: {kind: static}
          collider3d: {shape: box, width: 1, height: 1, depth: 1}
        children:
          - id: debris_fire
            mesh: sphere
            light: {kind: point}
      - id: street_lamp
        dataLayers: [night]
        mesh: sphere
        light: {kind: point}
      - id: npc
        dataLayers: [quest]
        mesh: capsule
        components:
          body3d: {kind: static}
          collider3d: {shape: box, width: 1, height: 1, depth: 1}
      - id: guide
        dataLayers: [guides]
        mesh: box
`

func buildDataLayerTown(t *testing.T, opts scenemodel.BuildOptions) (*sceneformat.SceneDoc, *scene3d.Scene, *scenemodel.Built) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(dataLayerTownYAML))
	if err != nil {
		t.Fatal(err)
	}
	world := scene3d.NewScene()
	built, err := scenemodel.BuildWith(doc, world.Root(), scenemodel.NewAssets(fstest.MapFS{}), opts)
	if err != nil {
		t.Fatal(err)
	}
	return doc, world, built
}

func rootOf(n *scene3d.Node) *scene3d.Node {
	for n.Parent() != nil {
		n = n.Parent()
	}
	return n
}

func drawableObjects(b *scenemodel.Built) []string {
	var ids []string
	for _, d := range b.Drawables {
		ids = append(ids, d.Object)
	}
	return ids
}

func lightObjects(b *scenemodel.Built) []string {
	var ids []string
	for _, l := range b.Lights {
		ids = append(ids, l.Object)
	}
	return ids
}

// TestBuildDataLayersInitialStates checks that Build leaves out the objects of unloaded and editor-only layers, builds those of loaded layers disabled, and gives them no physics body.
func TestBuildDataLayersInitialStates(t *testing.T) {
	_, _, built := buildDataLayerTown(t, scenemodel.BuildOptions{})
	for _, id := range []string{"rubble", "rubble_a", "rubble_b", "debris", "debris_fire", "guide"} {
		if built.Objects[id] != nil {
			t.Errorf("object %q is built, want it left out", id)
		}
	}
	if len(built.CSGColliders) != 0 {
		t.Errorf("CSGColliders = %v, want none while rubble is unloaded", built.CSGColliders)
	}
	if got, want := drawableObjects(built), []string{"hall", "hall_lamp", "street_lamp", "npc"}; !slices.Equal(got, want) {
		t.Errorf("drawables = %v, want %v", got, want)
	}
	if got, want := lightObjects(built), []string{"hall_lamp", "street_lamp"}; !slices.Equal(got, want) {
		t.Errorf("lights = %v, want %v", got, want)
	}
	npc := built.Objects["npc"]
	if npc == nil || npc.Enabled || npc.EffectiveEnabled() {
		t.Fatalf("npc node %v: want built and disabled in the loaded quest layer", npc)
	}
	if n := built.Objects["street_lamp"]; n == nil || !n.EffectiveEnabled() {
		t.Error("street_lamp is not built and enabled in the active night layer")
	}
	if got := built.DataLayerState("quest"); got != sceneformat.DataLayerLoaded {
		t.Errorf("DataLayerState(quest) = %q, want loaded", got)
	}
	if got := built.DataLayerState("undeclared"); got != sceneformat.DataLayerActive {
		t.Errorf("DataLayerState(undeclared) = %q, want active", got)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := phys.Bodies["npc"]; ok {
		t.Error("npc of the loaded quest layer has a physics body")
	}
	if items := built.AppendDrawItems(nil); len(items) != 3 {
		t.Errorf("AppendDrawItems drew %d parts, want 3 (the loaded npc is not drawn)", len(items))
	}
}

// TestBuildIgnoreDataLayers checks that BuildOptions.IgnoreDataLayers, which the editor's viewport sets, builds and enables every object whatever its data layers, and leaves the Built no layer to switch.
func TestBuildIgnoreDataLayers(t *testing.T) {
	_, _, built := buildDataLayerTown(t, scenemodel.BuildOptions{IgnoreDataLayers: true})
	for _, id := range []string{"hall", "hall_lamp", "rubble", "rubble_a", "rubble_b", "debris", "debris_fire", "street_lamp", "npc", "guide"} {
		if n := built.Objects[id]; n == nil || !n.EffectiveEnabled() {
			t.Errorf("object %q = %v with IgnoreDataLayers, want a built, enabled node", id, n)
		}
	}
	if built.CSGColliders["rubble"] == nil {
		t.Error("rubble has no CSG collider with IgnoreDataLayers")
	}
	if err := built.SetDataLayer("destroyed", sceneformat.DataLayerUnloaded); err == nil {
		t.Error("SetDataLayer switched a layer of a Built made with IgnoreDataLayers")
	}
}

// TestSetDataLayerLinesAndSockets checks that loading a layer adds its models' glTF line primitives and sockets to Built.Lines and Built.Sockets, and unloading it takes them out again.
func TestSetDataLayerLinesAndSockets(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
dataLayers:
  - name: props
    state: unloaded
layers:
  - name: level
    objects:
      - id: floor
        mesh: box
      - id: hero
        dataLayers: [props]
        model: models/rig.gltf
      - id: wires
        dataLayers: [props]
        model: models/lines.glb
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"models/rig.gltf":  &fstest.MapFile{Data: socketRigModelGLTF(t)},
		"models/lines.glb": &fstest.MapFile{Data: buildGLBWithLines(t)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Lines) != 0 || len(built.Sockets) != 0 {
		t.Fatalf("Build made %d lines and %d sockets for the unloaded props layer, want none", len(built.Lines), len(built.Sockets))
	}
	if err := built.SetDataLayer("props", sceneformat.DataLayerActive); err != nil {
		t.Fatal(err)
	}
	if len(built.Lines) != 3 || len(built.Sockets) != 4 {
		t.Fatalf("after loading props: %d lines and %d sockets, want 3 and 4", len(built.Lines), len(built.Sockets))
	}
	if _, ok := built.Socket("hero/HandR"); !ok {
		t.Error("Socket(hero/HandR) is missing after loading props")
	}
	if err := built.SetDataLayer("props", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatal(err)
	}
	if len(built.Lines) != 0 || len(built.Sockets) != 0 {
		t.Errorf("after unloading props: %d lines and %d sockets remain, want none", len(built.Lines), len(built.Sockets))
	}
	if _, ok := built.Socket("hero/HandR"); ok {
		t.Error("Socket(hero/HandR) still resolves after unloading props")
	}
}

// TestSetDataLayerLoadsAndUnloadsObjects is the acceptance test of #4171: activating the unloaded destroyed layer adds its objects with their children and colliders, and unloading the night layer removes its lamps.
func TestSetDataLayerLoadsAndUnloadsObjects(t *testing.T) {
	_, world, built := buildDataLayerTown(t, scenemodel.BuildOptions{PickColliders: true})
	if err := built.SetDataLayer("destroyed", sceneformat.DataLayerActive); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"rubble", "rubble_a", "rubble_b", "debris", "debris_fire"} {
		n := built.Objects[id]
		if n == nil || !n.EffectiveEnabled() || rootOf(n) != world.Root() {
			t.Fatalf("object %q = %v after activating destroyed, want an enabled node in the scene", id, n)
		}
	}
	if built.Objects["rubble_a"].Parent() != built.Objects["rubble"] || built.Objects["rubble"].Parent() != built.Layers["town"] {
		t.Error("rubble's nodes are not under their parents")
	}
	if built.CSGColliders["rubble"] == nil {
		t.Error("rubble has no CSG collider after activating destroyed")
	}
	if _, ok := built.Objects["debris"].Collider.(*scene3d.MeshCollider); !ok {
		t.Error("debris has no pick collider though BuildOptions.PickColliders is set")
	}
	if got, want := drawableObjects(built), []string{"hall", "hall_lamp", "rubble", "debris", "debris_fire", "street_lamp", "npc"}; !slices.Equal(got, want) {
		t.Errorf("drawables = %v, want %v in document order", got, want)
	}
	if got, want := lightObjects(built), []string{"hall_lamp", "debris_fire", "street_lamp"}; !slices.Equal(got, want) {
		t.Errorf("lights = %v, want %v in document order", got, want)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if phys.Bodies["debris"] == nil || phys.TriMeshes["rubble"] == nil {
		t.Errorf("physics bodies %v and trimeshes %v miss the loaded debris and rubble", phys.Bodies, phys.TriMeshes)
	}

	lamp := built.Objects["street_lamp"]
	if err := built.SetDataLayer("night", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"street_lamp", "hall_lamp"} {
		if built.Objects[id] != nil {
			t.Errorf("object %q is still built after unloading night", id)
		}
	}
	if lamp.Parent() != nil || lamp.Enabled {
		t.Error("the unloaded street lamp's node is still attached or enabled")
	}
	if got, want := lightObjects(built), []string{"debris_fire"}; !slices.Equal(got, want) {
		t.Errorf("lights = %v, want %v", got, want)
	}
	if got, want := drawableObjects(built), []string{"hall", "rubble", "debris", "debris_fire", "npc"}; !slices.Equal(got, want) {
		t.Errorf("drawables = %v, want %v", got, want)
	}

	if err := built.SetDataLayer("destroyed", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatal(err)
	}
	if built.Objects["rubble"] != nil || built.Objects["rubble_b"] != nil || built.CSGColliders["rubble"] != nil {
		t.Error("unloading destroyed left rubble or its CSG collider")
	}

	if err := built.SetDataLayer("quest", sceneformat.DataLayerActive); err != nil {
		t.Fatal(err)
	}
	if n := built.Objects["npc"]; !n.Enabled {
		t.Error("npc stays disabled after activating quest")
	}
	if err := built.SetDataLayer("quest", sceneformat.DataLayerLoaded); err != nil {
		t.Fatal(err)
	}
	if n := built.Objects["npc"]; n.Enabled {
		t.Error("npc stays enabled after setting quest back to loaded")
	}
}

// TestSetDataLayerErrors checks the errors of SetDataLayer.
func TestSetDataLayerErrors(t *testing.T) {
	_, _, built := buildDataLayerTown(t, scenemodel.BuildOptions{})
	if err := built.SetDataLayer("nope", sceneformat.DataLayerActive); err == nil {
		t.Error("SetDataLayer accepted an undeclared layer")
	}
	if err := built.SetDataLayer("night", "bright"); err == nil {
		t.Error("SetDataLayer accepted an invalid state")
	}
	var nilBuilt *scenemodel.Built
	if err := nilBuilt.SetDataLayer("night", sceneformat.DataLayerActive); err == nil {
		t.Error("SetDataLayer on a nil Built returned no error")
	}
}

// TestSetDataLayerFailedLoadChangesNothing checks that an object that fails to build when its layer loads leaves the Built and the layer's state as they were, and reports the object's document path.
func TestSetDataLayerFailedLoadChangesNothing(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
dataLayers:
  - name: extra
    state: unloaded
layers:
  - name: level
    objects:
      - id: floor
        mesh: box
      - id: crate
        dataLayers: [extra]
        mesh: box
        children:
          - id: lid
            mesh: box
          - id: broken
            mesh: box
            material: materials/missing.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fstest.MapFS{}))
	if err != nil {
		t.Fatal(err)
	}
	err = built.SetDataLayer("extra", sceneformat.DataLayerActive)
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !slices.Equal(fe.Path, []string{"layers", "0", "objects", "1", "children", "1", "material"}) {
		t.Fatalf("SetDataLayer error = %v, want a FieldError at the broken child's material", err)
	}
	if built.DataLayerState("extra") != sceneformat.DataLayerUnloaded {
		t.Error("the failed load changed the layer's state")
	}
	if built.Objects["crate"] != nil || built.Objects["lid"] != nil || len(built.Drawables) != 1 || len(built.Layers["level"].Children()) != 1 {
		t.Errorf("the failed load left objects behind: drawables %v", drawableObjects(built))
	}
}

// TestDataLayersMatchBuiltScene checks that sceneformat.BuiltScene and scenemodel.Built agree on which objects exist and are active for the same document through a series of layer states, parent layers included.
func TestDataLayersMatchBuiltScene(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
dataLayers:
  - name: world
  - name: town
    parent: world
    state: loaded
  - name: quest
    state: unloaded
  - name: night
layers:
  - name: a
    objects:
      - id: gate
        mesh: box
        dataLayers: [town]
        children:
          - id: guard
            mesh: capsule
            dataLayers: [quest]
            children:
              - id: torch
                mesh: sphere
                dataLayers: [night]
          - id: banner
            mesh: plane
      - id: well
        mesh: cylinder
        dataLayers: [world, night]
  - name: b
    objects:
      - id: chest
        mesh: box
        dataLayers: [quest]
        children:
          - id: coin
            mesh: sphere
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{}))
	if err != nil {
		t.Fatal(err)
	}
	scene, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			ids = append(ids, o.ID)
			return true
		})
	}
	check := func(step string) {
		t.Helper()
		for _, id := range ids {
			bo := scene.Objects[id]
			n := built.Objects[id]
			if (bo != nil) != (n != nil) {
				t.Errorf("%s: object %q exists in BuiltScene %v, in Built %v", step, id, bo != nil, n != nil)
				continue
			}
			if bo != nil && bo.Active() != n.EffectiveEnabled() {
				t.Errorf("%s: object %q active in BuiltScene %v, in Built %v", step, id, bo.Active(), n.EffectiveEnabled())
			}
		}
	}
	check("build")
	steps := []struct {
		layer string
		state sceneformat.DataLayerState
	}{
		{"quest", sceneformat.DataLayerActive},
		{"town", sceneformat.DataLayerActive},
		{"night", sceneformat.DataLayerLoaded},
		{"world", sceneformat.DataLayerUnloaded},
		{"quest", sceneformat.DataLayerLoaded},
		{"world", sceneformat.DataLayerActive},
		{"night", sceneformat.DataLayerUnloaded},
		{"night", sceneformat.DataLayerActive},
		{"quest", sceneformat.DataLayerActive},
	}
	for _, s := range steps {
		if err := scene.SetDataLayer(s.layer, s.state); err != nil {
			t.Fatal(err)
		}
		if err := built.SetDataLayer(s.layer, s.state); err != nil {
			t.Fatal(err)
		}
		if got := built.DataLayerState(s.layer); got != scene.DataLayerState(s.layer) {
			t.Errorf("DataLayerState(%q) = %q, BuiltScene has %q", s.layer, got, scene.DataLayerState(s.layer))
		}
		check(s.layer + "=" + string(s.state))
	}
}

// TestRendererFollowsDataLayers checks that a Renderer draws the objects SetDataLayer loads after it was created, drops them when they unload, and that a renderer created after a load draws them once.
func TestRendererFollowsDataLayers(t *testing.T) {
	_, _, built := buildDataLayerTown(t, scenemodel.BuildOptions{})
	sr := gpu.NewSoftwareRenderer(32, 24, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "datalayers"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 6, Z: 14}, math3d.DegToRad(60), 4.0/3.0, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	prepare := func(r *scenemodel.Renderer) render3d.RenderStats {
		t.Helper()
		stats, err := r.PrepareScene(cam)
		if err != nil {
			t.Fatal(err)
		}
		return stats
	}
	base := prepare(r)
	if r.DrawableCount() != 4 {
		t.Fatalf("DrawableCount = %d, want 4 (hall, hall_lamp, street_lamp and the loaded npc)", r.DrawableCount())
	}
	if err := built.SetDataLayer("destroyed", sceneformat.DataLayerActive); err != nil {
		t.Fatal(err)
	}
	loaded := prepare(r)
	if r.DrawableCount() != 7 || loaded.TotalItems != base.TotalItems+3 {
		t.Fatalf("after activating destroyed: DrawableCount = %d, items %d, want 7 and %d", r.DrawableCount(), loaded.TotalItems, base.TotalItems+3)
	}

	late, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "late"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = late.Close() })
	if stats := prepare(late); late.DrawableCount() != 7 || stats.TotalItems != loaded.TotalItems {
		t.Fatalf("renderer made after the load: DrawableCount = %d, items %d, want 7 and %d", late.DrawableCount(), stats.TotalItems, loaded.TotalItems)
	}

	if err := built.SetDataLayer("destroyed", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatal(err)
	}
	if stats := prepare(r); r.DrawableCount() != 4 || stats.TotalItems != base.TotalItems {
		t.Fatalf("after unloading destroyed: DrawableCount = %d, items %d, want 4 and %d", r.DrawableCount(), stats.TotalItems, base.TotalItems)
	}
	if stats := prepare(late); stats.TotalItems != base.TotalItems {
		t.Fatalf("renderer made after the load draws %d items after the unload, want %d", stats.TotalItems, base.TotalItems)
	}
}
