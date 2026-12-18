package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func makeInstanceTestAtlas(t *testing.T, uri string, frames ...string) *sprite.Atlas {
	t.Helper()
	var b strings.Builder
	b.WriteString(`{"frames": {`)
	for i, name := range frames {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + name + `": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}`)
	}
	b.WriteString(`}, "meta": {"scale": "1"}}`)
	atlas, err := sprite.LoadAtlas(core.ImageSource{URI: uri}, []byte(b.String()))
	if err != nil {
		t.Fatalf("LoadAtlas(%s): %v", uri, err)
	}
	return atlas
}

type mapSceneResolver struct {
	sceneformat.AtlasMap
	scenes map[string]*sceneformat.SceneDoc
}

func (r mapSceneResolver) Scene(p string) (*sceneformat.SceneDoc, error) {
	if d, ok := r.scenes[p]; ok {
		return d, nil
	}
	return nil, errors.New("scene not found: " + p)
}

func TestInstantiateAndFreeDocAndEncode(t *testing.T) {
	atlas := makeInstanceTestAtlas(t, "asset:actors.png", "hero", "goblin", "club")
	resolver := sceneformat.AtlasMap{"actors": atlas}

	levelDoc, err := sceneformat.Parse([]byte(`version: 1
name: arena
virtualWidth: 320
virtualHeight: 180
layers:
  - name: actors
    objects:
      - id: hero
        x: 32
        "y": 48
        sprite: {atlas: actors, frame: hero}
`))
	if err != nil {
		t.Fatal(err)
	}
	origEncoded, err := sceneformat.Encode(levelDoc)
	if err != nil {
		t.Fatal(err)
	}

	built, err := sceneformat.Build(levelDoc, resolver)
	if err != nil {
		t.Fatal(err)
	}

	enemyDoc, err := sceneformat.Parse([]byte(`version: 1
name: goblin
layers:
  - name: main
    objects:
      - id: body
        x: 4
        "y": -2
        sprite: {atlas: actors, frame: goblin}
        children:
          - id: weapon
            x: 8
            "y": 0
            sprite: {atlas: actors, frame: club}
`))
	if err != nil {
		t.Fatal(err)
	}

	inst, err := built.Instantiate(enemyDoc, resolver, sceneformat.InstanceOptions{
		Layer:  "actors",
		X:      100,
		Y:      80,
		Source: "prefabs/goblin.scene.yaml",
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if inst.Prefix != "goblin#1" || inst.Root == nil || inst.Root.ID != "goblin#1" {
		t.Fatalf("unexpected instance root: %+v", inst)
	}
	if built.Object("goblin#1") != inst.Root {
		t.Fatal("BuiltScene.Object did not find instance root")
	}
	body := built.Object("goblin#1/body")
	weapon := built.Object("goblin#1/weapon")
	if body == nil || weapon == nil {
		t.Fatalf("missing instanced children: body=%v weapon=%v", body, weapon)
	}
	if body.Sprite.X != 104 || body.Sprite.Y != 78 {
		t.Fatalf("body sprite pos = (%v, %v), want (104, 78)", body.Sprite.X, body.Sprite.Y)
	}
	if weapon.Sprite.X != 112 || weapon.Sprite.Y != 78 {
		t.Fatalf("weapon sprite pos = (%v, %v), want (112, 78)", weapon.Sprite.X, weapon.Sprite.Y)
	}

	// BuiltScene.Doc must reflect the added objects and encode/parse cleanly.
	withInstEncoded, err := sceneformat.Encode(built.Doc)
	if err != nil {
		t.Fatalf("Encode with instance: %v", err)
	}
	if !strings.Contains(string(withInstEncoded), "id: goblin#1") || !strings.Contains(string(withInstEncoded), "id: goblin#1/weapon") {
		t.Fatalf("encoded doc missing instanced objects:\n%s", string(withInstEncoded))
	}
	reparsed, err := sceneformat.Parse(withInstEncoded)
	if err != nil {
		t.Fatalf("Parse encoded doc with instance: %v", err)
	}
	if err := sceneformat.Validate(reparsed); err != nil {
		t.Fatalf("Validate reparsed doc: %v", err)
	}

	// Free removes root, children, and doc entries cleanly.
	if !built.Free(inst.Root.ID) {
		t.Fatal("Free returned false for live instance")
	}
	if built.Free(inst.Root.ID) {
		t.Fatal("second Free returned true; expected idempotent false")
	}
	if built.Free("nonexistent") {
		t.Fatal("Free of unknown ID returned true")
	}
	if !inst.Root.Freed() || !body.Freed() || !weapon.Freed() {
		t.Fatal("Freed() should be true on root and all descendants")
	}
	if built.Object("goblin#1") != nil || built.Object("goblin#1/body") != nil || built.Object("goblin#1/weapon") != nil {
		t.Fatal("freed objects still present in BuiltScene.Objects")
	}

	afterFreeEncoded, err := sceneformat.Encode(built.Doc)
	if err != nil {
		t.Fatalf("Encode after Free: %v", err)
	}
	if !bytes.Equal(afterFreeEncoded, origEncoded) {
		t.Fatalf("doc after Free does not match original:\ngot:\n%s\nwant:\n%s", afterFreeEncoded, origEncoded)
	}
}

func TestInstantiateDrawOrderAndBatchSplitting(t *testing.T) {
	atlasA := makeInstanceTestAtlas(t, "asset:a.png", "a0", "a10", "aNeg", "a20")
	atlasB := makeInstanceTestAtlas(t, "asset:b.png", "b5")
	resolver := sceneformat.AtlasMap{"a": atlasA, "b": atlasB}

	levelDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: main
    objects:
      - {id: first, z: 0, sprite: {atlas: a, frame: a0}}
      - {id: last, z: 10, sprite: {atlas: a, frame: a10}}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, resolver)
	if err != nil {
		t.Fatal(err)
	}
	layer := built.Layer("main")
	if len(layer.Batches) != 1 || len(layer.Batches[0].Sprites) != 2 {
		t.Fatalf("initial batches = %d, want 1 batch with 2 sprites", len(layer.Batches))
	}

	midDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - {id: mid, z: 5, sprite: {atlas: b, frame: b5}}
`))
	midInst, err := built.Instantiate(midDoc, resolver, sceneformat.InstanceOptions{Layer: "main", Prefix: "m"})
	if err != nil {
		t.Fatal(err)
	}
	// Inserting atlasB at Z=5 between atlasA(Z=0) and atlasA(Z=10) must split into 3 batches in exact Z order: 0, 5, 10.
	if len(layer.Batches) != 3 {
		t.Fatalf("batches after mid insert = %d, want 3", len(layer.Batches))
	}
	var zs []int
	for _, b := range layer.Batches {
		for _, sp := range b.Sprites {
			zs = append(zs, sp.Z)
		}
	}
	want := []int{0, 5, 10}
	if len(zs) != len(want) || zs[0] != 0 || zs[1] != 5 || zs[2] != 10 {
		t.Fatalf("batch draw Z order = %v, want %v", zs, want)
	}

	// Insert lower Z (-5) and higher Z (20).
	lowDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - {id: low, z: -5, sprite: {atlas: a, frame: aNeg}}
`))
	lowInst, err := built.Instantiate(lowDoc, resolver, sceneformat.InstanceOptions{Layer: "main", Prefix: "lo"})
	if err != nil {
		t.Fatal(err)
	}
	hiDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - {id: hi, z: 20, sprite: {atlas: a, frame: a20}}
`))
	hiInst, err := built.Instantiate(hiDoc, resolver, sceneformat.InstanceOptions{Layer: "main", Prefix: "hi"})
	if err != nil {
		t.Fatal(err)
	}

	zs = zs[:0]
	for _, b := range layer.Batches {
		for _, sp := range b.Sprites {
			zs = append(zs, sp.Z)
		}
	}
	if len(zs) != 5 || zs[0] != -5 || zs[1] != 0 || zs[2] != 5 || zs[3] != 10 || zs[4] != 20 {
		t.Fatalf("draw Z order after low+hi = %v, want [-5 0 5 10 20]", zs)
	}

	// Free mid (emptying middle batch), then free low and hi.
	built.Free(midInst.Root.ID)
	for _, b := range layer.Batches {
		if len(b.Sprites) == 0 {
			t.Fatal("empty batch was not pruned after Free")
		}
	}
	built.Free(lowInst.Root.ID)
	built.Free(hiInst.Root.ID)
	zs = zs[:0]
	for _, b := range layer.Batches {
		for _, sp := range b.Sprites {
			zs = append(zs, sp.Z)
		}
	}
	if len(zs) != 2 || zs[0] != 0 || zs[1] != 10 {
		t.Fatalf("draw Z order after freeing all instances = %v, want [0 10]", zs)
	}
}

func TestInstantiateParentedTransforms(t *testing.T) {
	atlas := makeInstanceTestAtlas(t, "asset:t.png", "turret")
	resolver := sceneformat.AtlasMap{"t": atlas}

	levelDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: world
    objects:
      - id: ship
        x: 100
        "y": 50
        rotation: 1.5707963267948966
        scaleX: 2
        scaleY: 2
        alpha: 0.5
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, resolver)
	if err != nil {
		t.Fatal(err)
	}

	turretDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - id: barrel
        x: 5
        "y": 0
        alpha: 0.5
        sprite: {atlas: t, frame: turret}
`))
	if err != nil {
		t.Fatal(err)
	}

	inst, err := built.Instantiate(turretDoc, resolver, sceneformat.InstanceOptions{
		Layer:  "world",
		Parent: "ship",
		X:      10,
		Y:      0,
		Prefix: "mount",
	})
	if err != nil {
		t.Fatal(err)
	}

	ship := built.Object("ship")
	barrel := built.Object("mount/barrel")
	if inst.Root.Parent != ship || barrel.Parent != inst.Root {
		t.Fatal("parent links not wired properly")
	}
	// Local (10+5, 0) = (15, 0) scaled by 2 = (30, 0), rotated +90deg = (0, 30), translated +(100, 50) = (100, 80).
	if math.Abs(float64(barrel.Sprite.X-100)) > 1e-3 || math.Abs(float64(barrel.Sprite.Y-80)) > 1e-3 {
		t.Fatalf("barrel sprite world pos = (%v, %v), want (100, 80)", barrel.Sprite.X, barrel.Sprite.Y)
	}
	if math.Abs(float64(barrel.WorldAlpha-0.25)) > 1e-5 || math.Abs(float64(barrel.Sprite.Alpha-0.25)) > 1e-5 {
		t.Fatalf("barrel alpha = %v (sprite=%v), want 0.25", barrel.WorldAlpha, barrel.Sprite.Alpha)
	}

	// Moving parent and calling Sync propagates into instanced children.
	ship.Doc.X = 120
	if !ship.Sync() {
		t.Fatal("ship.Sync returned false")
	}
	if math.Abs(float64(barrel.Sprite.X-120)) > 1e-3 || math.Abs(float64(barrel.Sprite.Y-80)) > 1e-3 {
		t.Fatalf("after ship.Sync barrel pos = (%v, %v), want (120, 80)", barrel.Sprite.X, barrel.Sprite.Y)
	}

	// Freeing parent frees the instanced subtree too.
	if !built.Free("ship") {
		t.Fatal("Free(ship) returned false")
	}
	if !inst.Root.Freed() || !barrel.Freed() || built.Object("mount") != nil || built.Object("mount/barrel") != nil {
		t.Fatal("freeing parent did not free instanced children")
	}
}

func TestInstantiatePrefixingAndCollisions(t *testing.T) {
	levelDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: actors
    objects:
      - id: goblin#2
      - id: taken/body
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, nil)
	if err != nil {
		t.Fatal(err)
	}

	namedDoc, _ := sceneformat.Parse([]byte(`version: 1
name: slime
layers:
  - name: p
    objects:
      - id: body
`))
	unnamedDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - id: body
`))

	// Source-based prefix skips colliding authored goblin#2.
	i1, err := built.Instantiate(unnamedDoc, nil, sceneformat.InstanceOptions{Layer: "actors", Source: "prefabs/goblin.scene.yaml"})
	if err != nil || i1.Prefix != "goblin#1" {
		t.Fatalf("i1 = (%v, %v), want goblin#1", i1, err)
	}
	i2, err := built.Instantiate(unnamedDoc, nil, sceneformat.InstanceOptions{Layer: "actors", Source: "prefabs/goblin.scene.yaml"})
	if err != nil || i2.Prefix != "goblin#3" {
		t.Fatalf("i2 = (%v, %v), want goblin#3 (skipping goblin#2)", i2, err)
	}

	// Freeing i1 does not alias goblin#1 on monotonic Instantiate, and i1.Root.Freed() stays true.
	built.Free(i1.Root.ID)
	i3, err := built.Instantiate(unnamedDoc, nil, sceneformat.InstanceOptions{Layer: "actors", Source: "prefabs/goblin.scene.yaml"})
	if err != nil || i3.Prefix != "goblin#4" {
		t.Fatalf("i3 = (%v, %v), want goblin#4", i3, err)
	}
	if !i1.Root.Freed() {
		t.Fatal("freed root pointer became un-freed after another Instantiate")
	}

	// Fallback to doc.Name when Source is empty.
	s1, err := built.Instantiate(namedDoc, nil, sceneformat.InstanceOptions{Layer: "actors"})
	if err != nil || s1.Prefix != "slime#1" {
		t.Fatalf("s1 = (%v, %v), want slime#1", s1, err)
	}
	// Fallback to "instance" when both Source and doc.Name are empty.
	u1, err := built.Instantiate(unnamedDoc, nil, sceneformat.InstanceOptions{Layer: "actors"})
	if err != nil || u1.Prefix != "instance#1" {
		t.Fatalf("u1 = (%v, %v), want instance#1", u1, err)
	}

	// Colliding explicit prefix (root or prefixed child) is refused.
	if _, err := built.Instantiate(unnamedDoc, nil, sceneformat.InstanceOptions{Layer: "actors", Prefix: "goblin#2"}); err == nil {
		t.Fatal("expected error for colliding explicit root prefix")
	}
	if _, err := built.Instantiate(unnamedDoc, nil, sceneformat.InstanceOptions{Layer: "actors", Prefix: "taken"}); err == nil {
		t.Fatal("expected error for colliding prefixed child id taken/body")
	}
}

func TestInstantiateEntityParentingAndComponentSpawn(t *testing.T) {
	type Health struct {
		HP int
	}
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "health",
		Fields: []sceneformat.Field{
			{Name: "hp", Kind: sceneformat.FieldInt, Default: 10, Min: sceneformat.Float64(1)},
		},
		Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
			entities.Set(w, e, Health{HP: fields["hp"].(int)})
			return nil
		},
	})

	levelDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: actors
    objects:
      - id: squad
        x: 50
        "y": 25
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	world := entities.NewWorld()
	levelEnts, err := sceneformat.SpawnEntities(built.Doc, world)
	if err != nil {
		t.Fatal(err)
	}

	enemyDoc, err := sceneformat.Parse([]byte(`version: 1
name: drone
layers:
  - name: main
    objects:
      - id: core
        x: 5
        "y": 3
        components:
          health: {hp: 25}
`))
	if err != nil {
		t.Fatal(err)
	}

	var destroyOrder []entities.Entity
	var removedRefs []string
	var removedHP []int
	entities.OnRemove[Health](world, func(_ entities.Entity, h *Health) {
		removedHP = append(removedHP, h.HP)
	})
	entities.OnRemove[sceneformat.ObjectRef](world, func(_ entities.Entity, ref *sceneformat.ObjectRef) {
		removedRefs = append(removedRefs, ref.ID)
	})
	world.OnDestroy(func(e entities.Entity) {
		destroyOrder = append(destroyOrder, e)
	})

	inst, err := built.Instantiate(enemyDoc, nil, sceneformat.InstanceOptions{
		Layer:      "actors",
		Parent:     "squad",
		X:          10,
		Y:          20,
		World:      world,
		Components: reg,
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	rootE := inst.Entities["drone#1"]
	coreE := inst.Entities["drone#1/core"]
	if !world.Alive(rootE) || !world.Alive(coreE) {
		t.Fatal("spawned entities not alive")
	}
	h := world.Hierarchy2D()
	if got, ok := h.Parent(rootE); !ok || got != levelEnts["squad"] {
		t.Fatalf("root entity parent = (%v, %v), want squad %v", got, ok, levelEnts["squad"])
	}
	if got, ok := h.Parent(coreE); !ok || got != rootE {
		t.Fatalf("core entity parent = (%v, %v), want root %v", got, ok, rootE)
	}
	wTr, ok := h.WorldTransform(coreE)
	if !ok || wTr.X != 65 || wTr.Y != 48 {
		t.Fatalf("core entity world transform = (%+v, %v), want (65, 48)", wTr, ok)
	}
	hp, ok := entities.Get[Health](world, coreE)
	if !ok || hp.HP != 25 {
		t.Fatalf("Health component = (%+v, %v), want 25", hp, ok)
	}

	// Free destroys child entity before root entity, firing OnRemove and OnDestroy, keeping squad alive.
	if !built.Free(inst.Root.ID) {
		t.Fatal("Free returned false")
	}
	if world.Alive(rootE) || world.Alive(coreE) {
		t.Fatal("instanced entities still alive after Free")
	}
	if !world.Alive(levelEnts["squad"]) {
		t.Fatal("parent entity should remain alive")
	}
	if len(removedHP) != 1 || removedHP[0] != 25 {
		t.Fatalf("OnRemove[Health] = %v, want [25]", removedHP)
	}
	if len(removedRefs) != 2 || removedRefs[0] != "drone#1/core" || removedRefs[1] != "drone#1" {
		t.Fatalf("OnRemove[ObjectRef] order = %v, want [drone#1/core drone#1]", removedRefs)
	}
	if len(destroyOrder) != 2 || destroyOrder[0] != coreE || destroyOrder[1] != rootE {
		t.Fatalf("OnDestroy order = %v, want [%v %v]", destroyOrder, coreE, rootE)
	}
}

func TestSignalsAddRemovePreservesStateAndRebindsDocs(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	if err := sceneformat.RegisterTimerComponent(reg); err != nil {
		t.Fatal(err)
	}

	gateOpens := 0
	chimes := 0
	var diedIDs []string
	var lastSourceDoc *sceneformat.ObjectDoc
	var lastSourceID string
	timerTicks := 0

	reg.MustRegister(sceneformat.ComponentType{
		Name:   "lever",
		Events: []sceneformat.Event{{Name: "pull"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "gate",
		Handlers: []sceneformat.Handler{{
			Name: "open",
			Func: func(c sceneformat.Call) { gateOpens++ },
		}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "bell",
		Events: []sceneformat.Event{{Name: "ring"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "chime",
		Handlers: []sceneformat.Handler{{
			Name: "sound",
			Func: func(c sceneformat.Call) { chimes++ },
		}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "core",
		Events: []sceneformat.Event{{Name: "hit"}},
		Handlers: []sceneformat.Handler{{
			Name: "tick",
			Func: func(c sceneformat.Call) { timerTicks++ },
		}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "enemy",
		Events: []sceneformat.Event{{Name: "died"}},
		Handlers: []sceneformat.Handler{{
			Name: "die",
			Func: func(c sceneformat.Call) {
				lastSourceDoc = c.Source
				lastSourceID = c.Source.ID
				_ = c.Signals.Emit(c.Target.ID, "enemy.died", nil)
			},
		}},
	})

	levelDoc, err := sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: world
    objects:
      - {id: lever, components: {lever: {}}}
      - {id: gate, components: {gate: {}}}
      - {id: bell, components: {bell: {}}}
      - {id: chime, components: {chime: {}}}
      - {id: dummy, components: {enemy: {}}}
connections:
  - {from: lever, event: pull, to: gate, handler: open, once: true}
  - {from: bell, event: ring, to: chime, handler: sound}
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	world := entities.NewWorld()
	_, sig, err := sceneformat.SpawnConnected(built.Doc, world, reg, built)
	if err != nil {
		t.Fatal(err)
	}
	built.Signals = sig

	// Spend the once-connection and enqueue a pending event BEFORE instantiating.
	if err := sig.Emit("lever", "pull", nil); err != nil {
		t.Fatal(err)
	}
	if gateOpens != 1 {
		t.Fatalf("gateOpens = %d, want 1", gateOpens)
	}
	if err := sig.Enqueue("bell", "ring", nil); err != nil {
		t.Fatal(err)
	}
	// Wildcard listener registered before instancing must hear newly added objects.
	stopWild, err := sig.Listen("", "enemy.died", func(c sceneformat.Call) {
		diedIDs = append(diedIDs, c.Source.ID)
	}, sceneformat.ListenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer stopWild()

	enemyDoc, err := sceneformat.ParseWith([]byte(`version: 1
name: mob
layers:
  - name: p
    objects:
      - id: body
        components:
          core: {}
          enemy: {}
          timer: {seconds: 0.5, autostart: true}
connections:
  - {from: body, event: core.hit, to: body, handler: enemy.die}
  - {from: body, event: timer.timeout, to: body, handler: core.tick}
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatal(err)
	}

	instA, err := built.Instantiate(enemyDoc, nil, sceneformat.InstanceOptions{Layer: "world", Signals: sig})
	if err != nil {
		t.Fatalf("Instantiate A: %v", err)
	}
	instB, err := built.Instantiate(enemyDoc, nil, sceneformat.InstanceOptions{Layer: "world", Signals: sig})
	if err != nil {
		t.Fatalf("Instantiate B: %v", err)
	}

	// Existing once-connection state and pending queued event must be preserved!
	if err := sig.Emit("lever", "pull", nil); err != nil {
		t.Fatal(err)
	}
	if gateOpens != 1 {
		t.Fatalf("once-connection state was lost after Add: gateOpens=%d", gateOpens)
	}
	if err := sig.Flush(); err != nil {
		t.Fatal(err)
	}
	if chimes != 1 {
		t.Fatalf("pending queued event was lost after Add: chimes=%d", chimes)
	}

	// Internal prefab connection + wildcard listener + timer work on spawned instances.
	if err := sig.Emit("mob#1/body", "core.hit", nil); err != nil {
		t.Fatalf("Emit on mob#1/body: %v", err)
	}
	if len(diedIDs) != 1 || diedIDs[0] != "mob#1/body" {
		t.Fatalf("wildcard listener diedIDs = %v, want [mob#1/body]", diedIDs)
	}
	if err := sig.Update(500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := sig.Flush(); err != nil {
		t.Fatal(err)
	}
	if timerTicks != 2 {
		t.Fatalf("timerTicks = %d, want 2 (one per mob)", timerTicks)
	}

	// Enqueue events from both bell and mob#1, then Free mob#1 BEFORE Flush:
	// bell must still fire, mob#1's event must be dropped, and mob#2's ObjectDoc pointer must stay valid after shift!
	if err := sig.Enqueue("bell", "ring", nil); err != nil {
		t.Fatal(err)
	}
	if err := sig.Enqueue("mob#1/body", "core.hit", nil); err != nil {
		t.Fatal(err)
	}
	if !built.Free(instA.Root.ID) {
		t.Fatal("Free(instA) returned false")
	}
	if err := sig.Flush(); err != nil {
		t.Fatal(err)
	}
	if chimes != 2 {
		t.Fatalf("chimes after Remove+Flush = %d, want 2", chimes)
	}
	if len(diedIDs) != 1 {
		t.Fatalf("removed mob#1 event still fired on Flush: diedIDs=%v", diedIDs)
	}
	if err := sig.Emit("mob#1/body", "core.hit", nil); err == nil {
		t.Fatal("expected error emitting on freed mob#1/body")
	}

	// After freeing instA, instB shifted left in layer.Doc.Objects; verify Signals rebound instB's *ObjectDoc!
	if err := sig.Emit("mob#2/body", "core.hit", nil); err != nil {
		t.Fatalf("Emit on mob#2/body after sibling Free: %v", err)
	}
	mob2Body := built.Object("mob#2/body")
	if lastSourceDoc != mob2Body.Doc || lastSourceID != "mob#2/body" {
		t.Fatalf("stale ObjectDoc pointer in Signals after sibling Free: got %p (%q), want %p (%q)", lastSourceDoc, lastSourceID, mob2Body.Doc, mob2Body.Doc.ID)
	}

	// Free instB and confirm timer stops completely.
	built.Free(instB.Root.ID)
	timerTicks = 0
	_ = sig.Update(time.Second)
	_ = sig.Flush()
	if timerTicks != 0 {
		t.Fatalf("freed mob timers still fired: timerTicks=%d", timerTicks)
	}
}

func TestInstantiateFailureLeavesSceneUnchanged(t *testing.T) {
	atlas := makeInstanceTestAtlas(t, "asset:ok.png", "ok")
	resolver := sceneformat.AtlasMap{"ok": atlas}

	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "fail_spawn",
		Spawn: func(_ *entities.World, _ entities.Entity, _ map[string]any) error {
			return errors.New("boom")
		},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name:     "no_func",
		Events:   []sceneformat.Event{{Name: "ping"}},
		Handlers: []sceneformat.Handler{{Name: "pong"}}, // nil Func
	})

	levelDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: main
    objects:
      - id: anchor
        x: 10
        "y": 10
        rotation: 0.5
        scaleX: 2
        scaleY: 1
  - name: other
    objects:
      - id: on_other
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, resolver)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, resolver)
	if err != nil {
		t.Fatal(err)
	}
	world := entities.NewWorld()
	_, sig, err := sceneformat.SpawnConnected(built.Doc, world, reg, built)
	if err != nil {
		t.Fatal(err)
	}
	origYAML, _ := sceneformat.Encode(built.Doc)
	origObjCount := len(built.Objects)
	origEntCount := world.Count()

	validDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - id: body
`))
	tilemapDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    tilemap:
      tileset: ok
      tileWidth: 16
      tileHeight: 16
      width: 1
      height: 1
      data: [1]
`))
	missingFrameDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - {id: s, sprite: {atlas: ok, frame: missing}}
`))
	shearedDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - {id: s, rotation: 0.7, sprite: {atlas: ok, frame: ok}}
`))
	badSpawnDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - id: first
      - {id: second, components: {fail_spawn: {}}}
`))
	badConnDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - {id: a, components: {no_func: {}}}
connections:
  - {from: a, event: ping, to: a, handler: pong}
`))
	badLightDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - {id: lamp, components: {light2d: {color: not-a-color}}}
`))
	badPhysDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - {id: box, components: {collider2d: {shape: sprite}}}
`))
	otherWorld := entities.NewWorld()
	disposedWorld := entities.NewWorld()
	disposedWorld.Dispose()

	cases := []struct {
		name string
		doc  *sceneformat.SceneDoc
		opts sceneformat.InstanceOptions
	}{
		{"nil_doc", nil, sceneformat.InstanceOptions{Layer: "main"}},
		{"empty_layer", validDoc, sceneformat.InstanceOptions{}},
		{"missing_layer", validDoc, sceneformat.InstanceOptions{Layer: "nope"}},
		{"missing_parent", validDoc, sceneformat.InstanceOptions{Layer: "main", Parent: "nope"}},
		{"parent_wrong_layer", validDoc, sceneformat.InstanceOptions{Layer: "main", Parent: "on_other"}},
		{"nan_position", validDoc, sceneformat.InstanceOptions{Layer: "main", X: float32(math.NaN())}},
		{"colliding_prefix", validDoc, sceneformat.InstanceOptions{Layer: "main", Prefix: "anchor"}},
		{"tilemap_scene", tilemapDoc, sceneformat.InstanceOptions{Layer: "main"}},
		{"missing_frame", missingFrameDoc, sceneformat.InstanceOptions{Layer: "main"}},
		{"sheared_sprite", shearedDoc, sceneformat.InstanceOptions{Layer: "main", Parent: "anchor"}},
		{"component_spawn_error", badSpawnDoc, sceneformat.InstanceOptions{Layer: "main", World: world, Components: reg}},
		{"connection_missing_func", badConnDoc, sceneformat.InstanceOptions{Layer: "main", Signals: sig}},
		{"invalid_light2d", badLightDoc, sceneformat.InstanceOptions{Layer: "main"}},
		{"invalid_physics_sprite_shape", badPhysDoc, sceneformat.InstanceOptions{Layer: "main"}},
		{"mismatched_world", validDoc, sceneformat.InstanceOptions{Layer: "main", World: otherWorld, Signals: sig}},
		{"disposed_world", validDoc, sceneformat.InstanceOptions{Layer: "main", World: disposedWorld}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := built.Instantiate(tc.doc, resolver, tc.opts); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if len(built.Objects) != origObjCount {
				t.Fatalf("Objects changed on failure: got %d, want %d", len(built.Objects), origObjCount)
			}
			if world.Count() != origEntCount {
				t.Fatalf("World entity count changed on failure: got %d, want %d", world.Count(), origEntCount)
			}
			if ps.HasPhysics() {
				t.Fatal("PhysicsScene mutated on failure")
			}
			if built.Lights2D != nil {
				t.Fatal("Lights2D mutated on failure")
			}
			gotYAML, _ := sceneformat.Encode(built.Doc)
			if !bytes.Equal(gotYAML, origYAML) {
				t.Fatalf("BuiltScene.Doc changed on failure:\ngot:\n%s\nwant:\n%s", gotYAML, origYAML)
			}
		})
	}
}

func TestInstantiateCycleDetectionAndDepthCap(t *testing.T) {
	levelDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: main
`))
	built, err := sceneformat.Build(levelDoc, nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Static self-cycle via Source and ObjectDoc.Scene.
	selfCycleDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: p
    objects:
      - {id: sub, scene: prefabs/self.scene.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	res := mapSceneResolver{scenes: map[string]*sceneformat.SceneDoc{
		"prefabs/self.scene.yaml": selfCycleDoc,
	}}
	if _, err := built.Instantiate(selfCycleDoc, res, sceneformat.InstanceOptions{
		Layer:  "main",
		Source: "prefabs/self.scene.yaml",
	}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected static cycle error, got: %v", err)
	}

	// 2. Runtime recursive cycle via ComponentType.Spawn calling Instantiate on the same doc.
	world := entities.NewWorld()
	var recursiveDoc *sceneformat.SceneDoc
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "spawner",
		Spawn: func(w *entities.World, _ entities.Entity, _ map[string]any) error {
			_, err := built.Instantiate(recursiveDoc, nil, sceneformat.InstanceOptions{
				Layer:      "main",
				Source:     "prefabs/rec.scene.yaml",
				World:      w,
				Components: reg,
			})
			return err
		},
	})
	recursiveDoc, err = sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - {id: node, components: {spawner: {}}}
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := built.Instantiate(recursiveDoc, nil, sceneformat.InstanceOptions{
		Layer:      "main",
		Source:     "prefabs/rec.scene.yaml",
		World:      world,
		Components: reg,
	}); err == nil || !strings.Contains(err.Error(), "cyclic") {
		t.Fatalf("expected runtime cycle error, got: %v", err)
	}
	if len(built.Objects) != 0 || world.Count() != 0 {
		t.Fatalf("cyclic runtime instantiate leaked state: objects=%d entities=%d", len(built.Objects), world.Count())
	}

	// 3. Runtime depth cap with distinct documents.
	depthReg := sceneformat.NewComponentRegistry()
	depthReg.MustRegister(sceneformat.ComponentType{
		Name: "nest",
		Spawn: func(w *entities.World, _ entities.Entity, _ map[string]any) error {
			nextDoc := &sceneformat.SceneDoc{
				Version: 1,
				Layers: []sceneformat.LayerDoc{{
					Name:    "p",
					Objects: []sceneformat.ObjectDoc{{ID: "n", Components: map[string]any{"nest": map[string]any{}}}},
				}},
			}
			_, err := built.Instantiate(nextDoc, nil, sceneformat.InstanceOptions{
				Layer:      "main",
				World:      w,
				Components: depthReg,
			})
			return err
		},
	})
	rootNestDoc := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name:    "p",
			Objects: []sceneformat.ObjectDoc{{ID: "n", Components: map[string]any{"nest": map[string]any{}}}},
		}},
	}
	if _, err := built.Instantiate(rootNestDoc, nil, sceneformat.InstanceOptions{
		Layer:      "main",
		World:      world,
		Components: depthReg,
	}); err == nil || !strings.Contains(err.Error(), "deeper than") {
		t.Fatalf("expected depth cap error, got: %v", err)
	}
	if len(built.Objects) != 0 || world.Count() != 0 {
		t.Fatalf("depth-capped instantiate leaked state: objects=%d entities=%d", len(built.Objects), world.Count())
	}
}

func TestFreeDeferredDuringUpdateStepAndPhysicsStep(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	_ = sceneformat.RegisterOnScreen(reg)
	_ = sceneformat.RegisterBehaviorComponents(reg)
	_ = sceneformat.RegisterPhysicsComponents(reg)

	var seenLiveInsideHandler bool
	var secondFreeInsideHandler bool
	reg.MustRegister(sceneformat.ComponentType{
		Name: "reaper",
		Handlers: []sceneformat.Handler{{
			Name: "kill",
			Func: func(c sceneformat.Call) {
				b := c.Context.(*sceneformat.BuiltScene)
				if !b.Free(c.Source.ID) {
					t.Error("expected first Free during Update to return true")
				}
				seenLiveInsideHandler = b.Object(c.Source.ID) != nil
				secondFreeInsideHandler = b.Free(c.Source.ID)
			},
		}},
	})

	levelDoc, err := sceneformat.Parse([]byte(`version: 1
virtualWidth: 200
virtualHeight: 200
layers:
  - name: world
    objects:
      - {id: reaper, components: {reaper: {}}}
      - id: watcher
        x: 50
        "y": 50
        components:
          on_screen: {width: 16, height: 16}
connections:
  - {from: watcher, event: on_screen.entered, to: reaper, handler: kill}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := sceneformat.Connect(built.Doc, reg, built)
	if err != nil {
		t.Fatal(err)
	}
	built.ScreenSignals = sig
	built.Signals = sig

	watcher := built.Object("watcher")
	built.Update(16 * time.Millisecond)

	if !seenLiveInsideHandler {
		t.Fatal("Free during Update was not deferred until end of Update")
	}
	if secondFreeInsideHandler {
		t.Fatal("second Free during same Update should return false")
	}
	if built.Object("watcher") != nil || !watcher.Freed() {
		t.Fatal("watcher was not freed by end of Update")
	}

	// Deferred Free during PhysicsScene.Step trigger callback.
	physDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: world
    objects:
      - id: zone
        x: 10
        "y": 10
        components:
          trigger2d: {shape: box, width: 40, height: 40}
      - id: mover
        x: 10
        "y": 10
        components:
          body2d: {kind: kinematic}
          collider2d: {shape: box, width: 10, height: 10}
`))
	builtPhys, err := sceneformat.Build(physDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(builtPhys, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var liveInTrigger bool
	ps.OnTrigger = func(ev sceneformat.PhysicsTriggerEvent) {
		if ev.Kind == sceneformat.TriggerEnter {
			builtPhys.Free(ev.BodyID)
			liveInTrigger = builtPhys.Object(ev.BodyID) != nil
		}
	}
	ps.Step(16 * time.Millisecond)
	if !liveInTrigger {
		t.Fatal("Free during PhysicsScene.Step was not deferred until end of step")
	}
	if builtPhys.Object("mover") != nil || ps.Bodies2D["mover"] != nil {
		t.Fatal("mover was not torn down at end of PhysicsScene.Step")
	}

	// Explicit QueueFree / FlushFree outside of Update/Step.
	if !builtPhys.QueueFree("zone") {
		t.Fatal("QueueFree(zone) returned false")
	}
	if builtPhys.QueueFree("zone") {
		t.Fatal("second QueueFree(zone) should return false")
	}
	if builtPhys.Object("zone") == nil {
		t.Fatal("QueueFree tore down immediately instead of waiting for FlushFree")
	}
	if n := builtPhys.FlushFree(); n != 1 {
		t.Fatalf("FlushFree() = %d, want 1", n)
	}
	if builtPhys.Object("zone") != nil || ps.Triggers2D["zone"] != nil {
		t.Fatal("zone still present after FlushFree")
	}
}

func TestInstantiateRuntimeSubsystemsPhysicsLightsNav(t *testing.T) {
	// Start with a level containing two disconnected 2D nav regions and NO lights.
	levelDoc, err := sceneformat.Parse([]byte(`version: 1
virtualWidth: 320
virtualHeight: 180
layers:
  - name: world
    objects:
      - id: island_left
        x: 0
        "y": 0
        components:
          navregion2d:
            points: [[0, 0], [40, 0], [40, 40], [0, 40]]
      - id: island_right
        x: 80
        "y": 0
        components:
          navregion2d:
            points: [[0, 0], [40, 0], [40, 40], [0, 40]]
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if built.Lights2D != nil {
		t.Fatal("expected initial Lights2D == nil")
	}
	if built.NavMesh2D == nil {
		t.Fatal("expected initial NavMesh2D != nil")
	}
	// Verify islands are initially disconnected.
	start := core.Point{X: 10, Y: 20}
	goal := core.Point{X: 100, Y: 20}
	if _, ok := built.NavMesh2D.FindPath(start, goal); ok {
		t.Fatal("expected disconnected islands before instancing nav_link")
	}

	// 1. Instantiate a prefab with 2D physics, 3D physics, 2D light, 2D occluder, and 2D nav_link.
	prefabDoc, err := sceneformat.Parse([]byte(`version: 1
name: beacon
layers:
  - name: p
    objects:
      - id: unit
        x: 0
        "y": 0
        components:
          body2d: {kind: dynamic, mass: 1}
          collider2d: {shape: box, width: 16, height: 16}
          trigger2d: {shape: circle, radius: 12}
          body3d: {kind: static}
          collider3d: {shape: box, width: 2, height: 2, depth: 2}
          light2d: {color: "#ffcc66", radius: 64}
          occluder2d: {shape: rect, width: 10, height: 10}
          nav_link: {startX: 15, startY: 20, endX: 95, endY: 20, bidirectional: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := built.Instantiate(prefabDoc, nil, sceneformat.InstanceOptions{
		Layer: "world",
		X:     0,
		Y:     0,
	})
	if err != nil {
		t.Fatalf("Instantiate subsystem prefab: %v", err)
	}

	unitID := inst.Prefix + "/unit"
	// Physics 2D & 3D registered.
	if ps.Bodies2D[unitID] == nil || ps.RigidBodies2D[unitID] == nil || ps.Triggers2D[unitID] == nil {
		t.Fatal("2D physics body/rigid/trigger not registered on Instantiate")
	}
	if hits := ps.World2D.QueryOverlap(physics.BoxShape(physics.Box{X: -4, Y: -4, W: 8, H: 8})); len(hits) != 1 {
		t.Fatalf("World2D.QueryOverlap hits = %d, want 1", len(hits))
	}
	if ps.Bodies3D[unitID] == nil || len(ps.World3D.Bodies()) != 1 {
		t.Fatal("3D physics body not registered on Instantiate")
	}

	// Lights2D created and populated.
	if built.Lights2D == nil || len(built.Lights2D.Lights) != 1 || len(built.Lights2D.Occluders) != 1 {
		t.Fatalf("Lights2D = %+v, want 1 light and 1 occluder", built.Lights2D)
	}

	// NavMesh2D now connects the two islands via the instantiated nav_link!
	if pts, ok := built.NavMesh2D.FindPath(start, goal); !ok || len(pts) < 2 {
		t.Fatalf("expected path across instantiated nav_link, got (%v, %v)", pts, ok)
	}

	// Free removes ALL of physics 2D/3D, lights2d, occluders, and nav_link in the same step!
	if !built.Free(inst.Root.ID) {
		t.Fatal("Free returned false")
	}
	if ps.Bodies2D[unitID] != nil || ps.RigidBodies2D[unitID] != nil || ps.Triggers2D[unitID] != nil {
		t.Fatal("2D physics entries not removed on Free")
	}
	if hits := ps.World2D.QueryOverlap(physics.BoxShape(physics.Box{X: -4, Y: -4, W: 8, H: 8})); len(hits) != 0 {
		t.Fatalf("World2D.QueryOverlap hits after Free = %d, want 0", len(hits))
	}
	if len(ps.Rigid2D.Bodies) != 0 || len(ps.World2D.Triggers) != 0 || len(ps.Rigid2D.Triggers) != 0 {
		t.Fatal("physics worlds still hold freed bodies/triggers")
	}
	if ps.Bodies3D[unitID] != nil || len(ps.World3D.Bodies()) != 0 {
		t.Fatal("3D physics body not removed on Free")
	}
	if built.Lights2D != nil {
		t.Fatalf("Lights2D should be nil after removing last light/occluder with no ambient, got %+v", built.Lights2D)
	}
	if _, ok := built.NavMesh2D.FindPath(start, goal); ok {
		t.Fatal("expected islands disconnected again immediately after Free")
	}

	// Also verify dynamic navregion2d obstacle addition and removal.
	obsDoc, _ := sceneformat.Parse([]byte(`version: 1
layers:
  - name: p
    objects:
      - id: blocker
        components:
          navregion2d: {points: [[14, 2], [26, 2], [26, 38], [14, 38]], mode: obstacle}
`))
	obsInst, err := built.Instantiate(obsDoc, nil, sceneformat.InstanceOptions{Layer: "world"})
	if err != nil {
		t.Fatalf("Instantiate nav obstacle: %v", err)
	}
	// Center of left island (20,20) should no longer be inside a walkable polygon.
	if poly := built.NavMesh2D.FindPolygon(core.Point{X: 20, Y: 20}); poly >= 0 {
		t.Fatalf("expected nav obstacle to carve hole at (20, 20), got poly %d", poly)
	}
	built.Free(obsInst.Root.ID)
	if poly := built.NavMesh2D.FindPolygon(core.Point{X: 20, Y: 20}); poly < 0 {
		t.Fatal("expected (20, 20) walkable again after freeing nav obstacle")
	}
	_ = pathfind.NavArea(0)
}

func TestInstancePoolSteadyStateZeroAllocs(t *testing.T) {
	atlas := makeInstanceTestAtlas(t, "asset:bullet.png", "shot")
	resolver := sceneformat.AtlasMap{"fx": atlas}

	type BulletData struct {
		Damage int
	}
	hitCount := 0
	reg := sceneformat.NewComponentRegistry()
	_ = sceneformat.RegisterPhysicsComponents(reg)
	_ = sceneformat.RegisterLights2DComponents(reg)
	reg.MustRegister(sceneformat.ComponentType{
		Name: "bullet_data",
		Fields: []sceneformat.Field{
			{Name: "damage", Kind: sceneformat.FieldInt, Default: 5},
		},
		Events: []sceneformat.Event{{Name: "impact"}},
		Handlers: []sceneformat.Handler{{
			Name: "pop",
			Func: func(_ sceneformat.Call) { hitCount++ },
		}},
		Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
			entities.Set(w, e, BulletData{Damage: fields["damage"].(int)})
			return nil
		},
	})

	levelDoc, err := sceneformat.Parse([]byte(`version: 1
virtualWidth: 320
virtualHeight: 180
ambientColor: "#111122cc"
layers:
  - name: actors
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, resolver)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, resolver)
	if err != nil {
		t.Fatal(err)
	}
	world := entities.NewWorld()
	_, sig, err := sceneformat.SpawnConnected(built.Doc, world, reg, built)
	if err != nil {
		t.Fatal(err)
	}
	built.Signals = sig

	prefabDoc, err := sceneformat.ParseWith([]byte(`version: 1
name: bullet
layers:
  - name: p
    objects:
      - id: body
        sprite: {atlas: fx, frame: shot}
        components:
          body2d: {kind: kinematic, vx: 120}
          collider2d: {shape: circle, radius: 4}
          light2d: {color: "#ffaa44", radius: 24}
          bullet_data: {damage: 7}
connections:
  - {from: body, event: bullet_data.impact, to: body, handler: bullet_data.pop}
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatal(err)
	}

	pool, err := built.NewInstancePool(prefabDoc, resolver, sceneformat.InstanceOptions{
		Layer:      "actors",
		World:      world,
		Signals:    sig,
		Components: reg,
	})
	if err != nil {
		t.Fatalf("NewInstancePool: %v", err)
	}

	// Simulate 1000 instances/sec at 50Hz => 20 instances spawned & destroyed per step.
	const perStep = 20
	if err := pool.Prewarm(perStep); err != nil {
		t.Fatal(err)
	}
	active := make([]*sceneformat.Instance, perStep)

	step := func() {
		for i := 0; i < perStep; i++ {
			inst, err := pool.Spawn(float32(i*10), 40)
			if err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			active[i] = inst
		}
		for i := perStep - 1; i >= 0; i-- {
			built.Free(active[i].Root.ID)
			active[i] = nil
		}
	}

	// Warm up backing maps/slices across two full rounds.
	step()
	step()

	// Verify live state works mid-step before measuring allocs.
	probe, err := pool.Spawn(42, 84)
	if err != nil {
		t.Fatal(err)
	}
	bodyID := probe.Prefix + "/body"
	if built.Object(bodyID) == nil || ps.Bodies2D[bodyID] == nil || len(built.Lights2D.Lights) != 1 {
		t.Fatal("pooled instance missing runtime sprite/physics/light")
	}
	if err := sig.Emit(bodyID, "bullet_data.impact", nil); err != nil || hitCount != 1 {
		t.Fatalf("pooled instance signal failed: err=%v hitCount=%d", err, hitCount)
	}
	if !world.Alive(probe.Entities[bodyID]) {
		t.Fatal("pooled instance entity not alive")
	}
	built.Free(probe.Root.ID)
	if built.Object(bodyID) != nil || ps.Bodies2D[bodyID] != nil || len(built.Lights2D.Lights) != 0 || world.Count() != 0 {
		t.Fatal("pooled instance did not clean up completely on Free")
	}

	// Run 50 steps (50 * 20 = 1000 instances spawned and freed = 1 full second at 1000/sec) and assert 0 allocs/step.
	if allocs := testing.AllocsPerRun(50, step); allocs != 0 {
		t.Fatalf("steady-state 1000 instances/sec (20/step) allocated %.2f times/step, want 0", allocs)
	}
	if pool.Active() != 0 || pool.Available() < perStep {
		t.Fatalf("pool counts after steady state: active=%d available=%d", pool.Active(), pool.Available())
	}
}

func TestSignalsRemoveReentrantDuringDispatch(t *testing.T) {
	var sig *sceneformat.Signals
	var order []string
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "emitter",
		Events: []sceneformat.Event{{Name: "fire"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name: "recv",
		Handlers: []sceneformat.Handler{
			{Name: "dropSelf", Func: func(c sceneformat.Call) {
				order = append(order, "dropSelf:"+c.Target.ID)
				sig.Remove(c.Target.ID)
			}},
			{Name: "dropSource", Func: func(c sceneformat.Call) {
				order = append(order, "dropSource:"+c.Target.ID)
				sig.Remove(c.Source.ID)
			}},
			{Name: "record", Func: func(c sceneformat.Call) {
				order = append(order, "record:"+c.Target.ID)
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	doc := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "src1", Components: map[string]any{"emitter": map[string]any{}}},
				{ID: "src2", Components: map[string]any{"emitter": map[string]any{}}},
				{ID: "dst1", Components: map[string]any{"recv": map[string]any{}}},
				{ID: "dst2", Components: map[string]any{"recv": map[string]any{}}},
			},
		}},
		Connections: []sceneformat.ConnectionDoc{
			{From: "src1", Event: "emitter.fire", To: "dst1", Handler: "recv.dropSelf"},
			{From: "src1", Event: "emitter.fire", To: "dst2", Handler: "recv.record"},
			{From: "src2", Event: "emitter.fire", To: "dst2", Handler: "recv.dropSource"},
			{From: "src2", Event: "emitter.fire", To: "dst2", Handler: "recv.record"},
		},
	}

	var err error
	sig, err = sceneformat.Connect(doc, reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Also attach two listeners on src1 to verify re-entrant Remove inside listener does not panic.
	if _, err := sig.Listen("src1", "emitter.fire", func(c sceneformat.Call) {
		order = append(order, "listen1")
		sig.Remove("src1")
	}, sceneformat.ListenOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := sig.Listen("src1", "emitter.fire", func(c sceneformat.Call) {
		order = append(order, "listen2")
	}, sceneformat.ListenOptions{}); err != nil {
		t.Fatal(err)
	}

	// Removing dst1 in handler 1 must NOT panic and MUST still deliver to dst2; listener 1 removes src1 so listener 2 is skipped.
	if err := sig.Emit("src1", "emitter.fire", nil); err != nil {
		t.Fatalf("Emit(src1): %v", err)
	}
	want1 := []string{"dropSelf:dst1", "record:dst2", "listen1"}
	if !slices.Equal(order, want1) {
		t.Fatalf("order after src1 emit = %v, want %v", order, want1)
	}

	// Removing src2 in handler 1 must NOT panic and must skip remaining connections on src2.
	order = nil
	if err := sig.Emit("src2", "emitter.fire", nil); err != nil {
		t.Fatalf("Emit(src2): %v", err)
	}
	want2 := []string{"dropSource:dst2"}
	if !slices.Equal(order, want2) {
		t.Fatalf("order after src2 emit = %v, want %v", order, want2)
	}
}

func TestInstantiateRebindsUntrackedSignalsOnRealloc(t *testing.T) {
	var seenDoc *sceneformat.ObjectDoc
	var seenX float32
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "ping",
		Events: []sceneformat.Event{{Name: "fired"}},
	}); err != nil {
		t.Fatal(err)
	}

	baseDoc := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "base", X: 10, Components: map[string]any{"ping": map[string]any{}}},
			},
		}},
	}
	built, err := sceneformat.Build(baseDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Intentionally do NOT assign built.Signals = sig before Instantiate.
	sig, err := sceneformat.Connect(built.Doc, reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sig.Listen("base", "ping.fired", func(c sceneformat.Call) {
		seenDoc = c.Source
		seenX = c.Source.X
	}, sceneformat.ListenOptions{}); err != nil {
		t.Fatal(err)
	}

	prefab := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name:    "p",
			Space:   sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{ID: "item"}},
		}},
	}
	for i := 0; i < 8; i++ {
		if _, err := built.Instantiate(prefab, nil, sceneformat.InstanceOptions{
			Layer:   "world",
			Signals: sig,
		}); err != nil {
			t.Fatalf("Instantiate #%d: %v", i, err)
		}
	}

	liveBase := built.Object("base")
	liveBase.Doc.X = 777
	if err := sig.Emit("base", "ping.fired", nil); err != nil {
		t.Fatalf("Emit(base): %v", err)
	}
	if seenDoc != liveBase.Doc || seenX != 777 {
		t.Fatalf("Signals kept stale *ObjectDoc after first Instantiate realloc: got ptr=%p X=%v, want ptr=%p X=777", seenDoc, seenX, liveBase.Doc)
	}
}

func TestInstancePoolDynamicPhysicsEdgeCasesAndReentrantOnDestroy(t *testing.T) {
	baseDoc := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
		}},
	}
	built, err := sceneformat.Build(baseDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps.Rigid2D.GravityY = 500
	world := entities.NewWorld()

	// Register an OnDestroy hook that tries to re-entrantly free the parent root while the child is being destroyed.
	var reentrantFreeResult bool
	var parentIDToFree string
	world.OnDestroy(func(e entities.Entity) {
		if parentIDToFree != "" {
			reentrantFreeResult = built.Free(parentIDToFree)
		}
	})

	prefab := &sceneformat.SceneDoc{
		Version: 1,
		Name:    "crate",
		Layers: []sceneformat.LayerDoc{{
			Name:  "p",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID: "box",
				Components: map[string]any{
					"body2d":     map[string]any{"kind": "dynamic", "mass": 2.0, "gravityScale": 1.0},
					"collider2d": map[string]any{"shape": "box", "width": 16.0, "height": 16.0},
				},
			}},
		}},
	}

	pool, err := built.NewInstancePool(prefab, nil, sceneformat.InstanceOptions{
		Layer: "actors",
		World: world,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Prewarm guards.
	if err := pool.Prewarm(-1); err == nil {
		t.Fatal("expected error for negative Prewarm")
	}
	if err := pool.Prewarm(sceneformat.MaxResolvedObjects + 1); err == nil {
		t.Fatal("expected error for oversized Prewarm")
	}
	if err := pool.Prewarm(1); err != nil {
		t.Fatal(err)
	}

	// Spawn a dynamic body and step physics: InvMass must be initialized so gravity moves it!
	inst, err := pool.Spawn(100, 50)
	if err != nil {
		t.Fatal(err)
	}
	boxID := inst.Prefix + "/box"
	rb := ps.RigidBodies2D[boxID]
	if rb == nil || rb.InvMass <= 0 || rb.UserData != built.Object(boxID) {
		t.Fatalf("pooled dynamic RigidBody not initialized properly: %+v", rb)
	}
	startY := built.Object(boxID).Doc.Y
	for i := 0; i < 10; i++ {
		ps.Step(16 * time.Millisecond)
	}
	if built.Object(boxID).Doc.Y <= startY {
		t.Fatalf("pooled dynamic body did not fall under gravity: startY=%v after=%v", startY, built.Object(boxID).Doc.Y)
	}

	// Foreign instance must NOT be freed by pool.Free.
	foreign, err := built.Instantiate(prefab, nil, sceneformat.InstanceOptions{Layer: "actors", Prefix: "foreign"})
	if err != nil {
		t.Fatal(err)
	}
	if pool.Free(foreign) {
		t.Fatal("pool.Free(foreign) returned true, want false")
	}
	if built.Object(foreign.Root.ID) == nil {
		t.Fatal("pool.Free(foreign) unexpectedly freed foreign instance")
	}
	built.Free(foreign.Root.ID)

	// Re-entrant Free(parent) from child OnDestroy must return false and must NOT double-return the pool slot.
	parentIDToFree = inst.Root.ID
	if !pool.Free(inst) {
		t.Fatal("pool.Free(inst) returned false")
	}
	parentIDToFree = ""
	if reentrantFreeResult {
		t.Fatal("re-entrant Free(parent) during child OnDestroy returned true, want false")
	}
	if pool.Available() != 1 || pool.Active() != 0 {
		t.Fatalf("pool counts corrupted after re-entrant OnDestroy: available=%d active=%d", pool.Available(), pool.Active())
	}

	// Respawn reuses the slot cleanly with reset velocity and position.
	inst2, err := pool.Spawn(200, 30)
	if err != nil {
		t.Fatal(err)
	}
	rb2 := ps.RigidBodies2D[inst2.Prefix+"/box"]
	if rb2.VX != 0 || rb2.VY != 0 || rb2.X != 200 || rb2.Y != 30 {
		t.Fatalf("recycled dynamic body state not reset: pos=(%v,%v) vel=(%v,%v)", rb2.X, rb2.Y, rb2.VX, rb2.VY)
	}

	// Freeing a child of a pooled instance, then freeing the root and respawning must restore the full subtree cleanly.
	if !built.Free(inst2.Prefix + "/box") {
		t.Fatal("Free(pooled child) returned false")
	}
	if !pool.Free(inst2) {
		t.Fatal("pool.Free(inst2) returned false")
	}
	inst3, err := pool.Spawn(300, 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(inst3.Root.Children) != 1 || built.Object(inst3.Prefix+"/box") == nil || built.Object(inst3.Prefix+"/box").Doc == nil {
		t.Fatalf("respawned pooled instance missing restored child: children=%d", len(inst3.Root.Children))
	}
	pool.Free(inst3)

	// Partial 2D physics failure (valid trigger2d + invalid body2d on same object) must roll back with zero leaked triggers.
	badPhysDoc := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name:  "p",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID: "bad",
				Components: map[string]any{
					"trigger2d":  map[string]any{"shape": "box", "width": 10.0, "height": 10.0},
					"body2d":     map[string]any{"kind": "dynamic", "material": "missing.physmat.yaml"},
					"collider2d": map[string]any{"shape": "box", "width": 10.0, "height": 10.0},
				},
			}},
		}},
	}
	if _, err := built.Instantiate(badPhysDoc, nil, sceneformat.InstanceOptions{Layer: "actors"}); err == nil {
		t.Fatal("expected error for missing physics material")
	}
	if len(ps.World2D.Triggers) != 0 || len(ps.Triggers2D) != 0 {
		t.Fatalf("partial buildObject2D failure leaked triggers: World2D=%d map=%d", len(ps.World2D.Triggers), len(ps.Triggers2D))
	}
}
