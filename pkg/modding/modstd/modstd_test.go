package modstd_test

import (
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modstd"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func modFS(files map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for k, v := range files {
		m[k] = &fstest.MapFile{Data: []byte(v)}
	}
	return m
}

func callMod(t *testing.T, app *nsgotest.App, mgr *modding.Manager, modID, fn string, args ...any) (any, error) {
	t.Helper()
	var res any
	var err error
	app.Post(func() {
		mgr.Call(modID, fn, args, func(v any, e error) {
			res, err = v, e
		})
	})
	app.Settle()
	return res, err
}

func asNum(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	default:
		return 0, false
	}
}

func near(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestGameECSModule(t *testing.T) {
	type pos struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	type vel struct {
		DX float64 `json:"dx"`
		DY float64 `json:"dy"`
	}
	type stats struct {
		HP  int `json:"hp"`
		Max int `json:"max"`
	}
	type frozen struct{}

	w := entities.NewWorld()
	for _, fn := range []func() error{
		func() error { return entities.RegisterCodec[pos](w, "pos") },
		func() error { return entities.RegisterCodec[vel](w, "vel") },
		func() error { return entities.RegisterCodec[stats](w, "stats") },
		func() error { return entities.RegisterCodec[frozen](w, "frozen") },
	} {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
	}

	e1 := w.Spawn()
	e2 := w.Spawn()
	e3 := w.Spawn()
	entities.Set(w, e1, pos{X: 1, Y: 2})
	entities.Set(w, e1, vel{DX: 3, DY: 4})
	entities.Set(w, e1, stats{HP: 10, Max: 20})
	entities.Set(w, e2, pos{X: 5, Y: 6})
	entities.Set(w, e2, vel{DX: 7, DY: 8})
	entities.Set(w, e2, frozen{})
	entities.Set(w, e3, pos{X: 9, Y: 10})

	fsys := modFS(map[string]string{
		"rw/mod.yaml": `manifestVersion: 1
id: mod.ecs.rw
name: ECS RW
version: 1.0.0
entry: mod.ts
capabilities: [ecs.read, ecs.write]
`,
		"rw/mod.ts": `import * as ecs from "game/ecs";

export function runAll(e1: string, e3: string) {
	const list = ecs.codecs();
	const matched = ecs.query(["pos", "vel"], ["frozen"]);
	const isAlive = ecs.alive(e1);
	const hasPos = ecs.has(e1, "pos");
	const p = ecs.get(e1, "pos") as { x: number; y: number };
	p.x = 999; // mutating JS copy must not mutate Go store

	ecs.set(e1, "pos", { x: 42, y: 84 });
	ecs.patch(e1, "stats", { hp: 15 });
	const removed = ecs.remove(e1, "vel");
	const destroyed = ecs.destroy(e3);
	const e3AliveAfter = ecs.alive(e3);

	return { list, matched, isAlive, hasPos, removed, destroyed, e3AliveAfter };
}

export function tryInvalid(e1: string) {
	const errs: Record<string, string> = {};
	const capture = (k: string, fn: () => void) => {
		try {
			fn();
			errs[k] = "OK";
		} catch (e: any) {
			errs[k] = String(e?.message ?? e);
		}
	};
	capture("unknownQuery", () => ecs.query(["no_such"], []));
	capture("unknownHas", () => ecs.has(e1, "no_such"));
	capture("unknownGet", () => ecs.get(e1, "no_such"));
	capture("badHandle", () => ecs.alive("bad-ref"));
	capture("nanSet", () => ecs.set(e1, "pos", { x: Number.NaN, y: 0 }));
	capture("unknownField", () => ecs.patch(e1, "stats", { bogus: 1 }));
	let deep: any = { v: 1 };
	for (let i = 0; i < 20; i++) deep = { next: deep };
	capture("tooDeep", () => ecs.set(e1, "pos", deep));
	return errs;
}
`,
		"ro/mod.yaml": `manifestVersion: 1
id: mod.ecs.ro
name: ECS RO
version: 1.0.0
entry: mod.ts
capabilities: [ecs.read]
`,
		"ro/mod.ts": `import * as ecs from "game/ecs";

export function readAndTryWrite(e1: string) {
	const alive = ecs.alive(e1);
	let denied: any = null;
	try {
		ecs.set(e1, "pos", { x: 0, y: 0 });
	} catch (e: any) {
		denied = { code: e.code, permission: e.permission, resource: e.resource };
	}
	return { alive, denied };
}
`,
		"none/mod.yaml": `manifestVersion: 1
id: mod.ecs.none
name: ECS None
version: 1.0.0
entry: mod.ts
`,
		"none/mod.ts": `import { query } from "game/ecs";
export function probe() { return query(["pos"], []); }
`,
	})

	var mgr *modding.Manager
	var loadErr error
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		opts := modding.ManagerOptions{}
		modstd.AttachOptions(&opts, modstd.Bindings{
			ECS: &modstd.ECSBindings{World: w},
		})
		mgr = modding.NewManager(cx, opts)
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		loadErr = mgr.LoadAll()
		return core.View{}
	})

	if loadErr == nil {
		t.Fatal("LoadAll succeeded, want mod.ecs.none to fail import")
	}
	if info, _ := mgr.Info("mod.ecs.none"); info.State != modding.StateFailed {
		t.Fatalf("mod.ecs.none state = %v, want StateFailed", info.State)
	}

	e1Ref := modstd.FormatEntity(e1)
	e3Ref := modstd.FormatEntity(e3)

	res, err := callMod(t, app, mgr, "mod.ecs.rw", "runAll", e1Ref, e3Ref)
	if err != nil {
		t.Fatalf("runAll: %v", err)
	}
	obj := res.(map[string]any)
	matched := obj["matched"].([]any)
	if len(matched) != 1 || matched[0] != e1Ref {
		t.Fatalf("query matched = %#v, want [%s]", matched, e1Ref)
	}
	if obj["isAlive"] != true || obj["hasPos"] != true || obj["removed"] != true || obj["destroyed"] != true || obj["e3AliveAfter"] != false {
		t.Fatalf("runAll flags = %#v", obj)
	}
	gotPos, ok := entities.Get[pos](w, e1)
	if !ok || gotPos.X != 42 || gotPos.Y != 84 {
		t.Fatalf("Go pos after set = %+v, want {42 84}", gotPos)
	}
	gotStats, ok := entities.Get[stats](w, e1)
	if !ok || gotStats.HP != 15 || gotStats.Max != 20 {
		t.Fatalf("Go stats after patch = %+v, want {15 20}", gotStats)
	}
	if entities.Has[vel](w, e1) {
		t.Fatal("vel still present after remove")
	}
	if w.Alive(e3) {
		t.Fatal("e3 still alive after destroy")
	}

	invRes, err := callMod(t, app, mgr, "mod.ecs.rw", "tryInvalid", e1Ref)
	if err != nil {
		t.Fatalf("tryInvalid: %v", err)
	}
	for k, v := range invRes.(map[string]any) {
		if v == "OK" {
			t.Errorf("expected invalid ECS call %q to fail, but succeeded", k)
		}
	}

	// Read-only mod gets PermissionError (ACCESS_DENIED) on ecs.write.
	roRes, err := callMod(t, app, mgr, "mod.ecs.ro", "readAndTryWrite", e1Ref)
	if err != nil {
		t.Fatalf("readAndTryWrite: %v", err)
	}
	roObj := roRes.(map[string]any)
	if roObj["alive"] != true {
		t.Fatalf("ro alive = %#v, want true", roObj["alive"])
	}
	denied := roObj["denied"].(map[string]any)
	if denied["code"] != string(core.CodeAccessDenied) || denied["permission"] != modstd.CapECSWrite || denied["resource"] != "game/ecs.set" {
		t.Fatalf("ro denied = %#v, want ACCESS_DENIED for ecs.write / game/ecs.set", denied)
	}

	// Verify Go-level *modding.PermissionError directly via ModAPI.
	api, _ := mgr.API("mod.ecs.ro")
	permErr := api.RequireHost(modstd.CapECSWrite, "game/ecs.set")
	var pe *modding.PermissionError
	if !errors.Is(permErr, modding.ErrPermission) || !errors.As(permErr, &pe) || pe.HostCapability != modstd.CapECSWrite {
		t.Fatalf("RequireHost = %v, want *PermissionError(ecs.write)", permErr)
	}

	// Runtime SetHostGrant revocation blocks subsequent ecs.read calls immediately.
	app.Post(func() {
		if err := mgr.SetHostGrant("mod.ecs.ro", nil); err != nil {
			t.Errorf("SetHostGrant: %v", err)
		}
	})
	app.Settle()
	if _, err := callMod(t, app, mgr, "mod.ecs.ro", "readAndTryWrite", e1Ref); err == nil || !strings.Contains(err.Error(), "ecs.read") {
		t.Fatalf("after revoking ecs.read, err = %v, want ecs.read permission error", err)
	}
}

func TestGameScene3DModule(t *testing.T) {
	sc := scene3d.NewScene()
	anchor := scene3d.NewNode("anchor")
	anchor.SetPosition(math3d.Vec3{X: 10, Y: 0, Z: 0})
	anchor.DefineSocket("hand", math3d.Transform{
		Pos:   math3d.Vec3{X: 0, Y: 2, Z: 0},
		Rot:   math3d.QuatIdentity(),
		Scale: math3d.Vec3One(),
	})
	if err := sc.Add(anchor); err != nil {
		t.Fatal(err)
	}

	target := scene3d.NewNode("crate")
	target.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -5})
	target.SetLocalBounds(math3d.AABB{
		Min: math3d.Vec3{X: -1, Y: -1, Z: -1},
		Max: math3d.Vec3{X: 1, Y: 1, Z: 1},
	})
	target.AddTag("breakable")
	target.Layer = 1 << 2
	if err := sc.Add(target); err != nil {
		t.Fatal(err)
	}
	sc.RebuildBVH()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 100)

	var spawnedReqs []modstd.Spawn3DRequest
	fsys := modFS(map[string]string{
		"full/mod.yaml": `manifestVersion: 1
id: mod.scene.full
name: Scene Full
version: 1.0.0
entry: mod.ts
capabilities: [scene3d.read, scene3d.write, camera3d.control]
`,
		"full/mod.ts": `import * as s3d from "game/scene3d";

export function runAll() {
	const spawnedID = s3d.spawn3d("sword", {
		position: { x: 1, y: 0, z: 0 },
		euler: { x: 0, y: Math.PI / 2, z: 0, order: "YXZ" },
		scale: { x: 2, y: 2, z: 2 },
		parent: "anchor",
		socket: "hand",
		props: { damage: 25 },
	});

	const spawned = s3d.getNode(spawnedID);
	const crate = s3d.findNode("crate");
	const tagged = s3d.findNodesByTag("breakable");

	// Set world transform on child under translated anchor+socket (10, 2, 0).
	s3d.setWorldTransform(spawnedID, { position: { x: 15, y: 5, z: -3 } });
	const wt = s3d.getWorldTransform(spawnedID);
	const lt = s3d.getLocalTransform(spawnedID);

	// BVH raycast, querySphere, queryAABB against crate at (0, 0, -5) on layer 1<<2.
	const hits = s3d.raycast({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: -1 }, { layerMask: 1 << 2, maxDistance: 20 });
	const first = s3d.raycastFirst({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: -1 }, { layerMask: 1 << 2 });
	const sphereHits = s3d.querySphere({ x: 0, y: 0, z: -5 }, 2.0);
	const aabbHits = s3d.queryAABB({ x: -2, y: -2, z: -7 }, { x: 2, y: 2, z: -3 });

	// Visibility and layer toggles hide crate from subsequent raycasts.
	s3d.setVisible("crate", false);
	const afterHide = s3d.raycastFirst({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: -1 }, { layerMask: 1 << 2 });
	s3d.setVisible("crate", true);
	s3d.setLayer("crate", 1 << 4);
	const afterLayer = s3d.raycastFirst({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: -1 }, { layerMask: 1 << 4 });

	// Camera lookAt, screenRay, worldToScreen.
	s3d.cameraSetPosition({ x: 0, y: 0, z: 5 });
	s3d.cameraLookAt({ x: 0, y: 0, z: -5 });
	const camInfo = s3d.cameraGet();
	const screenRay = s3d.cameraScreenRay(640, 360, 1280, 720);
	const projected = s3d.cameraWorldToScreen({ x: 0, y: 0, z: -5 }, 1280, 720);

	return {
		spawnedID,
		spawnedName: spawned?.name,
		crateName: crate?.name,
		taggedCount: tagged.length,
		wt,
		lt,
		hitsCount: hits.length,
		firstNode: first?.nodeName,
		sphereCount: sphereHits.length,
		aabbCount: aabbHits.length,
		afterHide,
		afterLayerNode: afterLayer?.nodeName,
		camForwardZ: camInfo.forward.z,
		rayDirZ: screenRay.direction.z,
		projected,
	};
}

export function tryInvalid() {
	const errs: Record<string, string> = {};
	const capture = (k: string, fn: () => void) => {
		try {
			fn();
			errs[k] = "OK";
		} catch (e: any) {
			errs[k] = String(e?.message ?? e);
		}
	};
	capture("emptyPrefab", () => s3d.spawn3d("", {}));
	capture("bothRotEuler", () => s3d.spawn3d("x", { rotation: { x: 0, y: 0, z: 0, w: 1 }, euler: { x: 0, y: 0, z: 0 } }));
	capture("zeroQuat", () => s3d.spawn3d("x", { rotation: { x: 0, y: 0, z: 0, w: 0 } }));
	capture("nanPos", () => s3d.spawn3d("x", { position: { x: Number.NaN, y: 0, z: 0 } }));
	capture("socketNoParent", () => s3d.spawn3d("x", { socket: "hand" }));
	capture("unknownNode", () => s3d.setVisible("does-not-exist", false));
	capture("zeroRayDir", () => s3d.raycast({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: 0 }));
	capture("negRadius", () => s3d.querySphere({ x: 0, y: 0, z: 0 }, -1));
	capture("invertedAABB", () => s3d.queryAABB({ x: 5, y: 0, z: 0 }, { x: 1, y: 0, z: 0 }));
	capture("badViewport", () => s3d.cameraScreenRay(0, 0, 0, 720));
	capture("lookAtSelf", () => s3d.cameraLookAt({ x: 0, y: 0, z: 5 }));
	return errs;
}
`,
		"readonly/mod.yaml": `manifestVersion: 1
id: mod.scene.ro
name: Scene RO
version: 1.0.0
entry: mod.ts
capabilities: [scene3d.read]
`,
		"readonly/mod.ts": `import * as s3d from "game/scene3d";

export function checkPermissions() {
	const found = s3d.findNode("crate") !== null;
	const catchCap = (fn: () => void) => {
		try {
			fn();
			return null;
		} catch (e: any) {
			return { code: e.code, permission: e.permission, resource: e.resource };
		}
	};
	return {
		found,
		writeDenied: catchCap(() => s3d.spawn3d("x")),
		camDenied: catchCap(() => s3d.cameraLookAt({ x: 0, y: 0, z: 0 })),
	};
}
`,
	})

	var mgr *modding.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		opts := modding.ManagerOptions{}
		modstd.AttachOptions(&opts, modstd.Bindings{
			Scene3D: &modstd.Scene3DBindings{
				Scene:  sc,
				Camera: cam,
				OnSpawn: func(req modstd.Spawn3DRequest) (*scene3d.Node, error) {
					spawnedReqs = append(spawnedReqs, req)
					n := scene3d.NewNode(req.Prefab)
					n.SetLocal(math3d.Transform{Pos: req.Position, Rot: req.Rotation, Scale: req.Scale})
					return n, nil
				},
			},
		})
		mgr = modding.NewManager(cx, opts)
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		return core.View{}
	})

	res, err := callMod(t, app, mgr, "mod.scene.full", "runAll")
	if err != nil {
		t.Fatalf("runAll: %v", err)
	}
	obj := res.(map[string]any)
	if obj["spawnedName"] != "sword" || obj["crateName"] != "crate" {
		t.Fatalf("node names = %#v", obj)
	}
	if len(spawnedReqs) != 1 || spawnedReqs[0].Socket != "hand" || spawnedReqs[0].Parent != anchor {
		t.Fatalf("spawnedReqs = %+v", spawnedReqs)
	}
	wtPos := obj["wt"].(map[string]any)["position"].(map[string]any)
	wx, _ := asNum(wtPos["x"])
	wy, _ := asNum(wtPos["y"])
	wz, _ := asNum(wtPos["z"])
	if !near(wx, 15, 1e-3) || !near(wy, 5, 1e-3) || !near(wz, -3, 1e-3) {
		t.Fatalf("world pos = (%v,%v,%v), want (15,5,-3)", wx, wy, wz)
	}
	ltPos := obj["lt"].(map[string]any)["position"].(map[string]any)
	lx, _ := asNum(ltPos["x"])
	ly, _ := asNum(ltPos["y"])
	lz, _ := asNum(ltPos["z"])
	if !near(lx, 5, 1e-3) || !near(ly, 3, 1e-3) || !near(lz, -3, 1e-3) {
		t.Fatalf("local pos = (%v,%v,%v), want (5,3,-3)", lx, ly, lz)
	}
	if obj["firstNode"] != "crate" || obj["afterHide"] != nil || obj["afterLayerNode"] != "crate" {
		t.Fatalf("raycast results = %#v", obj)
	}
	if n, _ := asNum(obj["sphereCount"]); !(n >= 1) {
		t.Fatalf("sphereCount = %v, want >= 1", n)
	}
	if n, _ := asNum(obj["aabbCount"]); !(n >= 1) {
		t.Fatalf("aabbCount = %v, want >= 1", n)
	}
	if fz, _ := asNum(obj["camForwardZ"]); !near(fz, -1, 1e-3) {
		t.Fatalf("camForwardZ = %v, want -1", fz)
	}
	if rz, _ := asNum(obj["rayDirZ"]); !near(rz, -1, 1e-3) {
		t.Fatalf("rayDirZ = %v, want -1", rz)
	}
	proj := obj["projected"].(map[string]any)
	px, _ := asNum(proj["x"])
	py, _ := asNum(proj["y"])
	if proj["visible"] != true || !near(px, 640, 1e-1) || !near(py, 360, 1e-1) {
		t.Fatalf("projected = %#v, want centered visible", proj)
	}

	invRes, err := callMod(t, app, mgr, "mod.scene.full", "tryInvalid")
	if err != nil {
		t.Fatalf("tryInvalid: %v", err)
	}
	for k, v := range invRes.(map[string]any) {
		if v == "OK" {
			t.Errorf("expected invalid scene3d call %q to fail, but succeeded", k)
		}
	}

	roRes, err := callMod(t, app, mgr, "mod.scene.ro", "checkPermissions")
	if err != nil {
		t.Fatalf("checkPermissions: %v", err)
	}
	roObj := roRes.(map[string]any)
	if roObj["found"] != true {
		t.Fatalf("ro found = %#v, want true", roObj["found"])
	}
	wd := roObj["writeDenied"].(map[string]any)
	if wd["code"] != string(core.CodeAccessDenied) || wd["permission"] != modstd.CapScene3DWrite {
		t.Fatalf("writeDenied = %#v", wd)
	}
	cd := roObj["camDenied"].(map[string]any)
	if cd["code"] != string(core.CodeAccessDenied) || cd["permission"] != modstd.CapCamera3DControl {
		t.Fatalf("camDenied = %#v", cd)
	}
}

func TestGamePhysics3DModule(t *testing.T) {
	pw := physics3d.NewWorld()
	dyn := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}), physics3d.Vec3{X: 0, Y: 2, Z: 0}, 2)
	dyn.Tag = "crate"
	dyn.Layer = 1 << 1
	dynBody := pw.AddBody(dyn)

	stat := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.5, Z: 5}}), physics3d.Vec3{X: 0, Y: -0.5, Z: 0})
	stat.Tag = "floor"
	statBody := pw.AddBody(stat)

	fsys := modFS(map[string]string{
		"phys/mod.yaml": `manifestVersion: 1
id: mod.phys.all
name: Phys All
version: 1.0.0
entry: mod.ts
capabilities: [physics3d.query, physics3d.force]
`,
		"phys/mod.ts": `import * as p3d from "game/physics3d";

export function runAll() {
	const found = p3d.findBody("crate");
	const hits = p3d.raycast({ x: 0, y: 10, z: 0 }, { x: 0, y: -10, z: 0 });
	const firstLayer = p3d.raycastFirst({ x: 0, y: 10, z: 0 }, { x: 0, y: -10, z: 0 }, { layerMask: 1 << 1 });
	p3d.applyImpulse(found!.id, { x: 4, y: 0, z: 0 });
	p3d.applyForce(found!.id, { x: 0, y: 20, z: 0 }, 0.5); // impulse = (0, 10, 0), mass=2 => dv=(0, 5, 0)
	p3d.applyAngularImpulse(found!.id, { x: 0, y: 1, z: 0 });
	const after = p3d.getBody(found!.id);
	return {
		foundID: found?.id,
		hitsCount: hits.length,
		firstTag: firstLayer?.bodyTag,
		vel: after?.velocity,
		angVel: after?.angularVelocity,
	};
}

export function tryInvalid(staticID: number) {
	const errs: Record<string, string> = {};
	const capture = (k: string, fn: () => void) => {
		try {
			fn();
			errs[k] = "OK";
		} catch (e: any) {
			errs[k] = String(e?.message ?? e);
		}
	};
	capture("nanImpulse", () => p3d.applyImpulse(1, { x: Number.NaN, y: 0, z: 0 }));
	capture("zeroDT", () => p3d.applyForce(1, { x: 1, y: 0, z: 0 }, 0));
	capture("unknownBody", () => p3d.applyImpulse(9999, { x: 1, y: 0, z: 0 }));
	capture("staticBody", () => p3d.applyImpulse(staticID, { x: 1, y: 0, z: 0 }));
	capture("nanRay", () => p3d.raycast({ x: Number.POSITIVE_INFINITY, y: 0, z: 0 }, { x: 0, y: 0, z: 0 }));
	return errs;
}
`,
		"qonly/mod.yaml": `manifestVersion: 1
id: mod.phys.qonly
name: Phys Query Only
version: 1.0.0
entry: mod.ts
capabilities: [physics3d.query]
`,
		"qonly/mod.ts": `import * as p3d from "game/physics3d";

export function testDenied(id: number) {
	const hit = p3d.raycastFirst({ x: 0, y: 10, z: 0 }, { x: 0, y: -10, z: 0 });
	let denied: any = null;
	try {
		p3d.applyImpulse(id, { x: 1, y: 0, z: 0 });
	} catch (e: any) {
		denied = { code: e.code, permission: e.permission, resource: e.resource };
	}
	return { hitTag: hit?.bodyTag, denied };
}
`,
	})

	var mgr *modding.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		opts := modding.ManagerOptions{}
		modstd.AttachOptions(&opts, modstd.Bindings{
			Physics3D: &modstd.Physics3DBindings{World: pw},
		})
		mgr = modding.NewManager(cx, opts)
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		return core.View{}
	})

	res, err := callMod(t, app, mgr, "mod.phys.all", "runAll")
	if err != nil {
		t.Fatalf("runAll: %v", err)
	}
	obj := res.(map[string]any)
	if obj["firstTag"] != "crate" {
		t.Fatalf("firstTag = %#v, want crate", obj["firstTag"])
	}
	if n, _ := asNum(obj["hitsCount"]); n != 2 {
		t.Fatalf("hitsCount = %v, want 2", n)
	}
	// Mass=2: impulse (4,0,0) => vx=2; force (0,20,0)*0.5 => impulse (0,10,0) => vy=5.
	if !near(float64(dynBody.Vel.X), 2, 1e-3) || !near(float64(dynBody.Vel.Y), 5, 1e-3) || dynBody.AngVel.Y == 0 {
		t.Fatalf("dynBody Vel=%v AngVel=%v", dynBody.Vel, dynBody.AngVel)
	}

	invRes, err := callMod(t, app, mgr, "mod.phys.all", "tryInvalid", statBody.ID)
	if err != nil {
		t.Fatalf("tryInvalid: %v", err)
	}
	for k, v := range invRes.(map[string]any) {
		if v == "OK" {
			t.Errorf("expected invalid physics3d call %q to fail, but succeeded", k)
		}
	}

	qRes, err := callMod(t, app, mgr, "mod.phys.qonly", "testDenied", dynBody.ID)
	if err != nil {
		t.Fatalf("testDenied: %v", err)
	}
	qObj := qRes.(map[string]any)
	if qObj["hitTag"] != "crate" {
		t.Fatalf("hitTag = %#v, want crate", qObj["hitTag"])
	}
	denied := qObj["denied"].(map[string]any)
	if denied["code"] != string(core.CodeAccessDenied) || denied["permission"] != modstd.CapPhysics3DForce {
		t.Fatalf("denied = %#v, want ACCESS_DENIED for physics3d.force", denied)
	}
}

func buildTestAnimGraph(t *testing.T) *anim3d.Graph {
	t.Helper()
	idRot := math3d.QuatIdentity()
	one := math3d.Vec3One()
	makeAnim := func(name string, y float32) gltf.Animation {
		return gltf.Animation{
			Name:     name,
			Duration: 1.0,
			Channels: []gltf.AnimationChannel{
				{
					TargetNode:    0,
					Path:          gltf.PathTranslation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0, 1},
					Values:        []float32{0, y, 0, 0, y, 0},
					Stride:        3,
				},
			},
		}
	}
	doc := &gltf.Document{
		Nodes: []gltf.Node{{Name: "Root", Parent: -1, Rotation: idRot, Scale: one}},
		Skins: []gltf.Skin{{Name: "Skin", Skeleton: 0, Joints: []int{0}}},
		Animations: []gltf.Animation{
			makeAnim("Idle", 0),
			makeAnim("Run", 1),
			makeAnim("Jump", 2),
		},
	}
	const graphYAML = `type: animgraph
version: 1
model: hero.glb
params:
  - name: speed
    type: float
  - name: grounded
    type: bool
  - name: jump
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: idle
        states:
          - name: idle
            clip: Idle
          - name: run
            clip: Run
          - name: jump
            clip: Jump
        transitions:
          - from: idle
            to: run
            when: speed > 1
          - from: idle
            to: jump
            when: jump
          - from: run
            to: jump
            when: jump
`
	g, err := anim3d.ParseGraph([]byte(graphYAML), doc)
	if err != nil {
		t.Fatalf("ParseGraph: %v", err)
	}
	return g
}

func buildTestCustomMaterial(t *testing.T) *render3d.CustomMaterial {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })

	const wgsl = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let _t = textureSample(albedo, albedo_sampler, material.uv_scale);
	let s = select(0.5, 1.0, material.active != 0u);
	let l = max(dot(normalize(material.light_dir), vec3<f32>(0.0, 1.0, 0.0)), 0.0);
	return (material.tint + material.extra) * material.intensity * s * f32(material.steps) * (0.5 + l);
}
`
	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "test-mat",
		Language:     render3d.ShaderWGSL,
		Source:       wgsl,
		CameraLayout: camBuf.Layout(),
		Params: []render3d.ShaderParamDesc{
			{Name: "tint", Kind: render3d.ParamColor, Default: [4]float32{1, 1, 1, 1}},
			{Name: "intensity", Kind: render3d.ParamFloat, Default: float32(1)},
			{Name: "steps", Kind: render3d.ParamInt, Default: int32(2)},
			{Name: "active", Kind: render3d.ParamBool, Default: false},
			{Name: "uv_scale", Kind: render3d.ParamVec2, Default: [2]float32{1, 1}},
			{Name: "light_dir", Kind: render3d.ParamVec3, Default: [3]float32{0, 1, 0}},
			{Name: "extra", Kind: render3d.ParamVec4, Default: [4]float32{0, 0, 0, 0}},
			{Name: "albedo", Kind: render3d.ParamTexture},
		},
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	return mat
}

func TestGameAnim3DMaterialAIModules(t *testing.T) {
	graph := buildTestAnimGraph(t)
	mat := buildTestCustomMaterial(t)
	bb := ai.NewBlackboard()

	fsys := modFS(map[string]string{
		"driver/mod.yaml": `manifestVersion: 1
id: mod.driver
name: Driver
version: 1.0.0
entry: mod.ts
capabilities: [anim3d.write, material.write, ai.blackboard]
`,
		"driver/mod.ts": `import * as a3d from "game/anim3d";
import * as mat from "game/material";
import * as ai from "game/ai";

export function driveAll() {
	// anim3d
	a3d.setFloat("hero", "speed", 3.5);
	a3d.setFloat("hero", "parameters/base/weight", 0.75);
	a3d.setBool("hero", "grounded", true);
	a3d.trigger("hero", "jump");
	const speed = a3d.getFloat("hero", "speed");
	const weight = a3d.getFloat("hero", "parameters/base/weight");
	const grounded = a3d.getBool("hero", "grounded");
	const stateBefore = a3d.currentState("hero");
	const stateLayer = a3d.currentState("hero", "base");
	const traveled = a3d.travel("hero", "run");
	const traveledLayer = a3d.travel("hero", "jump", "base");

	// material
	const names = mat.paramNames("hero_mat");
	mat.setFloat("hero_mat", "intensity", 2.5);
	mat.setInt("hero_mat", "steps", 4);
	mat.setBool("hero_mat", "active", true);
	mat.setVec2("hero_mat", "uv_scale", { x: 2, y: 3 });
	mat.setVec3("hero_mat", "light_dir", { x: 0.5, y: 1.0, z: -0.25 });
	mat.setVec4("hero_mat", "extra", { x: 0.1, y: 0.2, z: 0.3, w: 0.4 });
	mat.setColor("hero_mat", "tint", { r: 0.25, g: 0.5, b: 0.75, a: 1.0 });
	mat.setParams("hero_mat", { intensity: 4.0, steps: 6 });

	// ai blackboard (all 7 kinds + missing key + remove)
	ai.setBool("boss", "enraged", true);
	ai.setInt("boss", "phase", 2);
	ai.setFloat("boss", "aggro", 0.85);
	ai.setString("boss", "stance", "charge");
	ai.setVec2("boss", "home2d", { x: 1, y: 2 });
	ai.setVec3("boss", "targetPos", { x: 3, y: 4, z: 5 });
	ai.setEntity("boss", "target", "entity:7:3");
	ai.setEntity("boss", "plainId", "9001");
	const gotBool = ai.get("boss", "enraged");
	const gotInt = ai.get("boss", "phase");
	const gotFloat = ai.get("boss", "aggro");
	const gotString = ai.get("boss", "stance");
	const gotVec2 = ai.get("boss", "home2d");
	const gotVec3 = ai.get("boss", "targetPos");
	const gotTarget = ai.get("boss", "target");
	const gotPlain = ai.get("boss", "plainId");
	const gotMissing = ai.get("boss", "no_such_key");
	const targetKind = ai.kind("boss", "target");
	const hasStance = ai.has("boss", "stance");
	ai.remove("boss", "stance");
	const keys = ai.keys("boss");

	return {
		speed,
		weight,
		grounded,
		stateBefore,
		stateLayer,
		traveled,
		traveledLayer,
		names,
		gotBool,
		gotInt,
		gotFloat,
		gotString,
		gotVec2,
		gotVec3,
		gotTarget,
		gotPlain,
		gotMissing,
		targetKind,
		hasStance,
		keys,
	};
}

export function tryInvalid() {
	const errs: Record<string, string> = {};
	const capture = (k: string, fn: () => void) => {
		try {
			fn();
			errs[k] = "OK";
		} catch (e: any) {
			errs[k] = String(e?.message ?? e);
		}
	};
	capture("animUnknownGraph", () => a3d.setFloat("nope", "speed", 1));
	capture("animUnknownParam", () => a3d.setFloat("hero", "nope", 1));
	capture("animWrongType", () => a3d.setFloat("hero", "grounded", 1));
	capture("animNaN", () => a3d.setFloat("hero", "speed", Number.NaN));
	capture("animUnknownNode", () => a3d.setFloat("hero", "parameters/nonexistent/weight", 0.5));
	capture("animUnsupportedProp", () => a3d.setFloat("hero", "parameters/base/blend_position", 0.5));
	capture("animTravelTooManyArgs", () => (a3d.travel as any)("hero", "run", "base", "extra"));
	capture("animStateTooManyArgs", () => (a3d.currentState as any)("hero", "base", "extra"));
	capture("matUnknown", () => mat.setFloat("nope", "intensity", 1));
	capture("matUnknownParam", () => mat.setFloat("hero_mat", "nope", 1));
	capture("matNaN", () => mat.setFloat("hero_mat", "intensity", Number.NaN));
	capture("matFracInt", () => mat.setInt("hero_mat", "steps", 1.5));
	capture("matTextureParam", () => mat.setParams("hero_mat", { albedo: null }));
	capture("matPartialAtomic", () => mat.setParams("hero_mat", { intensity: 99.0, bogus_param: 1 }));
	capture("aiUnknownBoard", () => ai.setBool("nope", "k", true));
	capture("aiEmptyKey", () => ai.setBool("boss", "", true));
	capture("aiNaN", () => ai.setFloat("boss", "aggro", Number.NaN));
	capture("aiIntOverflow", () => ai.setInt("boss", "phase", 1e20));
	capture("aiIntFrac", () => ai.setInt("boss", "phase", 1.5));
	capture("aiIntNaN", () => ai.setInt("boss", "phase", Number.NaN));
	capture("aiBadEntity", () => ai.setEntity("boss", "target", "not-an-entity"));
	return errs;
}

export function tryWriteEach() {
	const catchCap = (fn: () => void) => {
		try {
			fn();
			return { ok: true };
		} catch (e: any) {
			return { ok: false, code: e.code, permission: e.permission, resource: e.resource };
		}
	};
	return {
		material: catchCap(() => mat.setFloat("hero_mat", "intensity", 1.0)),
		anim3d: catchCap(() => a3d.setFloat("hero", "speed", 1.0)),
		ai: catchCap(() => ai.setBool("boss", "enraged", false)),
	};
}
`,
		"blocked/mod.yaml": `manifestVersion: 1
id: mod.blocked
name: Blocked
version: 1.0.0
entry: mod.ts
`,
		"blocked/mod.ts": `import { setFloat } from "game/material";
export function probe() { setFloat("hero_mat", "intensity", 1); }
`,
	})

	var mgr *modding.Manager
	var loadErr error
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		opts := modding.ManagerOptions{}
		modstd.AttachOptions(&opts, modstd.Bindings{
			Anim3D:   &modstd.Anim3DBindings{Graphs: map[string]*anim3d.Graph{"hero": graph}},
			Material: &modstd.MaterialBindings{Materials: map[string]*render3d.CustomMaterial{"hero_mat": mat}},
			AI:       &modstd.AIBindings{Blackboards: map[string]*ai.Blackboard{"boss": bb}},
		})
		mgr = modding.NewManager(cx, opts)
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		loadErr = mgr.LoadAll()
		return core.View{}
	})

	if loadErr == nil {
		t.Fatal("expected mod.blocked to fail import without material.write")
	}
	if info, _ := mgr.Info("mod.blocked"); info.State != modding.StateFailed {
		t.Fatalf("mod.blocked state = %v, want StateFailed", info.State)
	}

	res, err := callMod(t, app, mgr, "mod.driver", "driveAll")
	if err != nil {
		t.Fatalf("driveAll: %v", err)
	}
	obj := res.(map[string]any)
	if sp, _ := asNum(obj["speed"]); !near(sp, 3.5, 1e-4) {
		t.Fatalf("speed = %v, want 3.5", sp)
	}
	if wt, _ := asNum(obj["weight"]); !near(wt, 0.75, 1e-4) {
		t.Fatalf("weight = %v, want 0.75", wt)
	}
	if obj["grounded"] != true || obj["stateBefore"] != "idle" || obj["stateLayer"] != "idle" || obj["traveled"] != true || obj["traveledLayer"] != true {
		t.Fatalf("anim state = %#v", obj)
	}
	// Stepping anim3d graph consumes the jump trigger / travel.
	graph.Update(16 * time.Millisecond)
	if st := graph.CurrentState(); st != "run" && st != "jump" {
		t.Fatalf("graph CurrentState after Update = %q, want run or jump", st)
	}

	// Verify material uniform bytes were updated (intensity=4.0, steps=6, active=true, light_dir, extra).
	if !mat.Dirty() {
		t.Fatal("material should be marked dirty after writes")
	}
	raw := mat.UniformBytes()
	if off, ok := mat.ParamOffset("intensity"); !ok || math.Float32frombits(binary.LittleEndian.Uint32(raw[off:])) != 4.0 {
		t.Fatalf("material intensity uniform not updated to 4.0")
	}
	if off, ok := mat.ParamOffset("steps"); !ok || int32(binary.LittleEndian.Uint32(raw[off:])) != 6 {
		t.Fatalf("material steps uniform not updated to 6")
	}
	if off, ok := mat.ParamOffset("active"); !ok || binary.LittleEndian.Uint32(raw[off:]) != 1 {
		t.Fatalf("material active uniform not updated to 1")
	}
	if off, ok := mat.ParamOffset("light_dir"); !ok || math.Float32frombits(binary.LittleEndian.Uint32(raw[off:])) != 0.5 {
		t.Fatalf("material light_dir uniform not updated")
	}
	if off, ok := mat.ParamOffset("extra"); !ok || !near(float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+12:]))), 0.4, 1e-5) {
		t.Fatalf("material extra vec4 uniform not updated")
	}

	// Verify AI blackboard entries for all 7 kinds + missing key + remove.
	if obj["gotBool"] != true || obj["gotString"] != "charge" || obj["gotTarget"] != "entity:7:3" || obj["gotPlain"] != "9001" || obj["gotMissing"] != nil || obj["targetKind"] != "entity" || obj["hasStance"] != true {
		t.Fatalf("ai results = %#v", obj)
	}
	if gi, _ := asNum(obj["gotInt"]); gi != 2 {
		t.Fatalf("ai gotInt = %v, want 2", gi)
	}
	if gf, _ := asNum(obj["gotFloat"]); !near(gf, 0.85, 1e-6) {
		t.Fatalf("ai gotFloat = %v, want 0.85", gf)
	}
	if v2 := obj["gotVec2"].(map[string]any); v2["x"] == nil || v2["y"] == nil {
		t.Fatalf("ai gotVec2 = %#v", v2)
	}
	if v3 := obj["gotVec3"].(map[string]any); v3["x"] == nil || v3["y"] == nil || v3["z"] == nil {
		t.Fatalf("ai gotVec3 = %#v", v3)
	}
	if bb.Has("stance") {
		t.Fatal("stance should have been removed")
	}
	if entID, ok := bb.Entity("target"); !ok || entities.Entity(entID) != entities.MakeEntity(7, 3) {
		t.Fatalf("bb target entity = (%d, %v), want Entity(7:3)", entID, ok)
	}
	if v3, ok := bb.Vec3("targetPos"); !ok || v3 != (ai.Vec3{X: 3, Y: 4, Z: 5}) {
		t.Fatalf("bb targetPos = (%v, %v)", v3, ok)
	}

	invRes, err := callMod(t, app, mgr, "mod.driver", "tryInvalid")
	if err != nil {
		t.Fatalf("tryInvalid: %v", err)
	}
	for k, v := range invRes.(map[string]any) {
		if v == "OK" {
			t.Errorf("expected invalid anim3d/material/ai call %q to fail, but succeeded", k)
		}
	}
	// Verify failed mat.setParams was atomic (intensity stayed 4.0, not mutated to 99.0).
	if off, ok := mat.ParamOffset("intensity"); !ok || math.Float32frombits(binary.LittleEndian.Uint32(mat.UniformBytes()[off:])) != 4.0 {
		t.Fatalf("failed setParams mutated intensity from 4.0")
	}

	// Closing material causes subsequent writes to fail cleanly.
	if err := mat.Close(); err != nil {
		t.Fatalf("mat.Close: %v", err)
	}
	closedRes, err := callMod(t, app, mgr, "mod.driver", "tryWriteEach")
	if err != nil {
		t.Fatalf("tryWriteEach after close: %v", err)
	}
	if closedMat := closedRes.(map[string]any)["material"].(map[string]any); closedMat["ok"] != false {
		t.Fatalf("expected closed material write to fail, got %#v", closedMat)
	}

	// Runtime capability revocation returns ACCESS_DENIED for all three capabilities.
	app.Post(func() {
		if err := mgr.SetHostGrant("mod.driver", nil); err != nil {
			t.Errorf("SetHostGrant: %v", err)
		}
	})
	app.Settle()
	revokedRes, err := callMod(t, app, mgr, "mod.driver", "tryWriteEach")
	if err != nil {
		t.Fatalf("tryWriteEach after revoke: %v", err)
	}
	revMap := revokedRes.(map[string]any)
	for key, wantCap := range map[string]string{
		"material": modstd.CapMaterialWrite,
		"anim3d":   modstd.CapAnim3DWrite,
		"ai":       modstd.CapAIBlackboard,
	} {
		entry := revMap[key].(map[string]any)
		if entry["ok"] != false || entry["code"] != string(core.CodeAccessDenied) || entry["permission"] != wantCap {
			t.Fatalf("revoked %s call = %#v, want ACCESS_DENIED for %s", key, entry, wantCap)
		}
	}
}

func TestWriteModAPIDTSAnd2DSpawnCompat(t *testing.T) {
	// 1. WriteModAPIDTS emits game.d.ts + all 6 standard module .d.ts files via Surface.
	surf := modding.DefaultSurface("Demo3D", "0.1.0")
	modstd.AttachSurface(&surf, modstd.Bindings{
		ECS:       &modstd.ECSBindings{},
		Scene3D:   &modstd.Scene3DBindings{},
		Physics3D: &modstd.Physics3DBindings{},
		Anim3D:    &modstd.Anim3DBindings{},
		Material:  &modstd.MaterialBindings{},
		AI:        &modstd.AIBindings{},
	})
	if err := surf.Validate(); err != nil {
		t.Fatalf("Surface.Validate: %v", err)
	}

	dir := filepath.Join(t.TempDir(), "dts-all")
	if err := modding.WriteModAPIDTS(dir, surf.ManagerOptions(modding.GameBridge{})); err != nil {
		t.Fatalf("WriteModAPIDTS: %v", err)
	}

	gameDTS, err := os.ReadFile(filepath.Join(dir, "game.d.ts"))
	if err != nil {
		t.Fatalf("read game.d.ts: %v", err)
	}
	if string(gameDTS) != modding.GameAPIDTS {
		t.Fatal("game.d.ts differs from modding.GameAPIDTS")
	}
	want2DSpawn := "export function spawn(\n    prefab: string,\n    x: number,\n    y: number,\n    props?: Record<string, any>\n  ): string;"
	if !strings.Contains(string(gameDTS), want2DSpawn) {
		t.Fatal("game.d.ts missing backward-compatible 2D spawn signature")
	}

	expectedFiles := map[string][]string{
		"game/ecs.d.ts": {
			"Requires one of capabilities: ecs.read, ecs.write",
			"export declare function query(arg0: (string)[], ...arg1: ((string)[])[]): (string)[];",
			"export declare function patch(",
			"export declare function destroy(",
		},
		"game/scene3d.d.ts": {
			"Requires one of capabilities: scene3d.read, scene3d.write, camera3d.control",
			"export interface Spawn3DOptions",
			"export interface Transform3D",
			"export declare function spawn3d(arg0: string, ...arg1: (Spawn3DOptions | null)[]): string;",
			"export declare function raycast(arg0: Vec3, arg1: Vec3, ...arg2: (SceneRaycastOptions | null)[]): (SceneRayHit)[];",
			"export declare function raycastFirst(arg0: Vec3, arg1: Vec3, ...arg2: (SceneRaycastOptions | null)[]): SceneRayHit | null;",
			"export declare function querySphere(",
			"export declare function queryAABB(",
			"export declare function cameraLookAt(arg0: Vec3, ...arg1: (Vec3 | null)[]): void;",
			"export declare function cameraScreenRay(",
			"export declare function cameraWorldToScreen(",
		},
		"game/physics3d.d.ts": {
			"Requires one of capabilities: physics3d.query, physics3d.force",
			"export interface PhysicsRayHit",
			"export declare function raycast(arg0: Vec3, arg1: Vec3, ...arg2: (PhysicsRaycastOptions | null)[]): (PhysicsRayHit)[];",
			"export declare function raycastFirst(arg0: Vec3, arg1: Vec3, ...arg2: (PhysicsRaycastOptions | null)[]): PhysicsRayHit | null;",
			"export declare function applyImpulse(",
			"export declare function applyForce(",
		},
		"game/anim3d.d.ts": {
			"Requires capability: anim3d.write",
			"export declare function setFloat(",
			"export declare function setBool(",
			"export declare function trigger(",
			"export declare function travel(arg0: string, arg1: string, ...arg2: (string)[]): boolean;",
			"export declare function currentState(arg0: string, ...arg1: (string)[]): string;",
		},
		"game/material.d.ts": {
			"Requires capability: material.write",
			"export interface ColorRGBA",
			"export declare function setFloat(",
			"export declare function setBool(",
			"export declare function setParams(",
		},
		"game/ai.d.ts": {
			"Requires capability: ai.blackboard",
			"export declare function remove(",
			"export declare function setVec3(",
			"export declare function setEntity(",
		},
	}
	reservedKeywords := []string{"delete", "default", "class", "function", "return", "import", "export", "switch", "case", "new", "void", "typeof", "in"}
	for rel, wants := range expectedFiles {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		text := string(data)
		for _, w := range wants {
			if !strings.Contains(text, w) {
				t.Errorf("%s missing %q\ngot:\n%s", rel, w, text)
			}
		}
		for _, kw := range reservedKeywords {
			if strings.Contains(text, "export declare function "+kw+"(") {
				t.Errorf("%s declares invalid reserved-keyword function %q", rel, kw)
			}
		}
	}
	// Every exported function on every attached ModModule must appear in its .d.ts file.
	for _, m := range surf.HostModules {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(m.Name)+".d.ts"))
		if err != nil {
			t.Fatalf("read %s.d.ts: %v", m.Name, err)
		}
		text := string(data)
		for fnName := range m.Funcs {
			if !strings.Contains(text, "export declare function "+fnName+"(") {
				t.Errorf("%s.d.ts missing declaration for export %q", m.Name, fnName)
			}
		}
	}

	// 2. Opt-in subset: attaching only ECS emits only game.d.ts and game/ecs.d.ts.
	ecsOnlyDir := filepath.Join(t.TempDir(), "dts-ecs-only")
	var ecsOpts modding.ManagerOptions
	modstd.AttachOptions(&ecsOpts, modstd.Bindings{ECS: &modstd.ECSBindings{}})
	if err := modding.WriteModAPIDTS(ecsOnlyDir, ecsOpts); err != nil {
		t.Fatalf("WriteModAPIDTS(ecs-only): %v", err)
	}
	if _, err := os.Stat(filepath.Join(ecsOnlyDir, "game", "ecs.d.ts")); err != nil {
		t.Fatalf("missing game/ecs.d.ts: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ecsOnlyDir, "game", "scene3d.d.ts")); !os.IsNotExist(err) {
		t.Fatalf("unexpected game/scene3d.d.ts in ecs-only export")
	}

	// 3. WriteSDK succeeds with attached standard modules.
	sdkDir := filepath.Join(t.TempDir(), "sdk")
	if err := modding.WriteSDK(sdkDir, surf); err != nil {
		t.Fatalf("WriteSDK: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sdkDir, "game", "scene3d.d.ts")); err != nil {
		t.Fatalf("WriteSDK missing game/scene3d.d.ts: %v", err)
	}

	// 4. 2D game.spawn remains 100% backward compatible alongside attached 3D modules.
	var got2D modding.SpawnRequest
	fsys := modFS(map[string]string{
		"compat2d/mod.yaml": `manifestVersion: 1
id: mod.compat2d
name: Compat 2D
version: 1.0.0
entry: mod.ts
capabilities: [spawnEntity]
`,
		"compat2d/mod.ts": `import { spawn } from "game";
export function run() {
	return spawn("slime", 12.5, -4.25, { hp: 30 });
}
`,
	})
	var mgr *modding.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sc := scene3d.NewScene()
		opts := modding.ManagerOptions{
			Bridge: modding.GameBridge{
				OnSpawn: func(req modding.SpawnRequest) (string, error) {
					got2D = req
					return "slime-1", nil
				},
			},
		}
		modstd.AttachOptions(&opts, modstd.Bindings{
			Scene3D: &modstd.Scene3DBindings{Scene: sc},
		})
		mgr = modding.NewManager(cx, opts)
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		return core.View{}
	})
	id, err := callMod(t, app, mgr, "mod.compat2d", "run")
	if err != nil || id != "slime-1" {
		t.Fatalf("2D spawn = (%#v, %v), want (slime-1, nil)", id, err)
	}
	if got2D.Prefab != "slime" || got2D.X != 12.5 || got2D.Y != -4.25 {
		t.Fatalf("got2D = %+v", got2D)
	}
}

func TestMultiManagerIsolationAndDefaultSpawn3D(t *testing.T) {
	type hp struct {
		V int `json:"v"`
	}
	w1 := entities.NewWorld()
	w2 := entities.NewWorld()
	_ = entities.RegisterCodec[hp](w1, "hp")
	_ = entities.RegisterCodec[hp](w2, "hp")
	e1 := w1.Spawn()
	e2 := w2.Spawn()
	entities.Set(w1, e1, hp{V: 11})
	entities.Set(w2, e2, hp{V: 99})

	s1 := scene3d.NewScene()
	s2 := scene3d.NewScene()

	fsys := modFS(map[string]string{
		"iso/mod.yaml": `manifestVersion: 1
id: mod.iso
name: Isolation
version: 1.0.0
entry: mod.ts
capabilities: [ecs.read, scene3d.write, scene3d.read]
`,
		"iso/mod.ts": `import * as ecs from "game/ecs";
import * as s3d from "game/scene3d";

export function readFirstHP() {
	const ents = ecs.query(["hp"], []);
	return (ecs.get(ents[0], "hp") as { v: number }).v;
}

export function defaultSpawn() {
	const id = s3d.spawn3d("pillar", {
		position: { x: 1, y: 2, z: 3 },
		rotation: { x: 0, y: 0, z: 0, w: 1 },
		props: { kind: "stone" },
	});
	return s3d.getNode(id);
}
`,
	})

	var mgr1, mgr2 *modding.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var o1, o2 modding.ManagerOptions
		modstd.AttachOptions(&o1, modstd.Bindings{
			ECS:     &modstd.ECSBindings{World: w1},
			Scene3D: &modstd.Scene3DBindings{Scene: s1},
		})
		modstd.AttachOptions(&o2, modstd.Bindings{
			ECS:     &modstd.ECSBindings{World: w2},
			Scene3D: &modstd.Scene3DBindings{Scene: s2},
		})
		mgr1 = modding.NewManager(cx, o1)
		mgr2 = modding.NewManager(cx, o2)
		if _, err := mgr1.DiscoverFS(fsys); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr2.DiscoverFS(fsys); err != nil {
			t.Fatal(err)
		}
		if err := mgr1.LoadAll(); err != nil {
			t.Fatal(err)
		}
		if err := mgr2.LoadAll(); err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})

	v1, err := callMod(t, app, mgr1, "mod.iso", "readFirstHP")
	if err != nil {
		t.Fatalf("mgr1 readFirstHP: %v", err)
	}
	v2, err := callMod(t, app, mgr2, "mod.iso", "readFirstHP")
	if err != nil {
		t.Fatalf("mgr2 readFirstHP: %v", err)
	}
	n1, _ := asNum(v1)
	n2, _ := asNum(v2)
	if n1 != 11 || n2 != 99 {
		t.Fatalf("isolation failed: mgr1=%v mgr2=%v, want 11 and 99", n1, n2)
	}

	// Default spawn3d in mgr1 does not appear in s2.
	if _, err := callMod(t, app, mgr1, "mod.iso", "defaultSpawn"); err != nil {
		t.Fatalf("defaultSpawn: %v", err)
	}
	if s1.FindByName("pillar") == nil {
		t.Fatal("s1 missing default spawned pillar")
	}
	if s2.FindByName("pillar") != nil {
		t.Fatal("s2 unexpectedly received s1's spawned pillar")
	}
	if p := s1.FindByName("pillar"); p != nil {
		props, ok := p.Attachment("mod_props")
		if !ok || props.(map[string]any)["kind"] != "stone" {
			t.Fatalf("default spawn mod_props = (%#v, %v), want kind=stone", props, ok)
		}
	}
}

func TestHandleFormattingHighGenerationAndNilBindings(t *testing.T) {
	// High generation (> 2^21) round-trips losslessly through string handles.
	hi := entities.MakeEntity(12345, (1<<25)+7)
	ref := modstd.FormatEntity(hi)
	got, err := modstd.ParseEntity(ref)
	if err != nil || got != hi {
		t.Fatalf("ParseEntity(%q) = (%v, %v), want %v", ref, got, err, hi)
	}
	if modstd.FormatEntity(entities.Zero) != "" {
		t.Fatal("FormatEntity(Zero) must be empty")
	}
	for _, bad := range []string{"", "1:1", "entity:1:0", "entity:abc:1", "entity:1:2:3", "entity:-1:1"} {
		if _, err := modstd.ParseEntity(bad); err == nil {
			t.Errorf("ParseEntity(%q) succeeded, want error", bad)
		}
	}
	if modstd.FormatNodeID(nil) != "" {
		t.Fatal("FormatNodeID(nil) must be empty")
	}
	for _, bad := range []string{"", "node:", "node:0", "node:abc", "123"} {
		if _, err := modstd.ParseNodeID(bad); err == nil {
			t.Errorf("ParseNodeID(%q) succeeded, want error", bad)
		}
	}

	// Nil bindings return errors cleanly without panicking when invoked from a mod.
	fsys := modFS(map[string]string{
		"nilcheck/mod.yaml": `manifestVersion: 1
id: mod.nilcheck
name: NilCheck
version: 1.0.0
entry: mod.ts
capabilities: [ecs.read, scene3d.read, camera3d.control, physics3d.query]
`,
		"nilcheck/mod.ts": `import * as ecs from "game/ecs";
import * as s3d from "game/scene3d";
import * as p3d from "game/physics3d";

export function run() {
	const out: Record<string, boolean> = {};
	const checkErr = (k: string, fn: () => void) => {
		try { fn(); out[k] = false; } catch { out[k] = true; }
	};
	checkErr("ecs", () => ecs.codecs());
	checkErr("scene", () => s3d.findNode("x"));
	checkErr("cam", () => s3d.cameraGet());
	checkErr("phys", () => p3d.findBody("x"));
	return out;
}
`,
	})
	var mgr *modding.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var opts modding.ManagerOptions
		modstd.AttachOptions(&opts, modstd.Bindings{
			ECS:       &modstd.ECSBindings{},
			Scene3D:   &modstd.Scene3DBindings{},
			Physics3D: &modstd.Physics3DBindings{},
		})
		mgr = modding.NewManager(cx, opts)
		_, _ = mgr.DiscoverFS(fsys)
		_ = mgr.LoadAll()
		return core.View{}
	})
	res, err := callMod(t, app, mgr, "mod.nilcheck", "run")
	if err != nil {
		t.Fatalf("nilcheck run: %v", err)
	}
	for k, v := range res.(map[string]any) {
		if v != true {
			t.Errorf("nil binding %q did not return error", k)
		}
	}
}

func TestAdversarialNumericOverflowBoundsAndReversePermissions(t *testing.T) {
	type pos struct {
		X float64 `json:"x"`
	}
	w := entities.NewWorld()
	if err := entities.RegisterCodec[pos](w, "pos"); err != nil {
		t.Fatal(err)
	}
	liveE := w.Spawn()
	deadE := w.Spawn()
	entities.Set(w, liveE, pos{X: 1})
	entities.Set(w, deadE, pos{X: 2})
	w.Destroy(deadE)

	sc := scene3d.NewScene()
	crate := scene3d.NewNode("crate")
	crate.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -5})
	crate.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	if err := sc.Add(crate); err != nil {
		t.Fatal(err)
	}

	singularParent := scene3d.NewNode("singular")
	singularParent.SetScale(math3d.Vec3{X: 0, Y: 1, Z: 1})
	singularChild := scene3d.NewNode("singular_child")
	singularChild.SetPosition(math3d.Vec3{X: 1, Y: 2, Z: 3})
	_ = singularParent.AddChild(singularChild)
	_ = sc.Add(singularParent)

	// Non-uniformly scaled parent with a rotated child produces shear when setting a rotated world transform.
	shearParent := scene3d.NewNode("shear_parent")
	shearParent.SetScale(math3d.Vec3{X: 2, Y: 1, Z: 1})
	shearChild := scene3d.NewNode("shear_child")
	_ = shearParent.AddChild(shearChild)
	_ = sc.Add(shearParent)

	// Tiny parent scale causes parentInv * desiredWorld to overflow float32 for huge world positions.
	tinyParent := scene3d.NewNode("tiny_parent")
	tinyParent.SetScale(math3d.Vec3{X: 1e-10, Y: 1e-10, Z: 1e-10})
	tinyChild := scene3d.NewNode("tiny_child")
	tinyChild.SetPosition(math3d.Vec3{X: 7, Y: 8, Z: 9})
	_ = tinyParent.AddChild(tinyChild)
	_ = sc.Add(tinyParent)
	sc.RebuildBVH()

	cam1 := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
	cam2 := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 10, Y: 0, Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
	activeCam := cam1

	pw := physics3d.NewWorld()
	sleepBody := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}), physics3d.Vec3{X: 0, Y: 2, Z: 0}, 2)
	sleepBody.Tag = "sleeper"
	sleepBody.Sleeping = true
	sleeper := pw.AddBody(sleepBody)

	lightBody := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}), physics3d.Vec3{X: 5, Y: 2, Z: 0}, 0.01)
	lightBody.Tag = "light"
	lightBody.Vel = physics3d.Vec3{X: 1, Y: 2, Z: 3}
	lightBody.Sleeping = true
	light := pw.AddBody(lightBody)

	kinBody := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}), physics3d.Vec3{X: -5, Y: 2, Z: 0}, 1)
	kinBody.Tag = "kin"
	kinBody.Kinematic = true
	kin := pw.AddBody(kinBody)

	lockedBody := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}), physics3d.Vec3{X: 0, Y: 2, Z: 10}, 1)
	lockedBody.Tag = "locked"
	lockedBody.AllowedDOFs = physics3d.LockLinearX | physics3d.LockAngularAll
	locked := pw.AddBody(lockedBody)

	fsys := modFS(map[string]string{
		"adv/mod.yaml": `manifestVersion: 1
id: mod.adv
name: Adversarial
version: 1.0.0
entry: mod.ts
capabilities: [ecs.read, ecs.write, scene3d.read, scene3d.write, camera3d.control, physics3d.query, physics3d.force]
`,
		"adv/mod.ts": `import * as ecs from "game/ecs";
import * as s3d from "game/scene3d";
import * as p3d from "game/physics3d";

export function testSceneAndCam(liveRef: string, deadRef: string, sleeperID: number, lightID: number, kinID: number, lockedID: number) {
	// 1. Optional trailing args omitted cleanly.
	const qOmitted = ecs.query(["pos"]);
	const spawnedDefault = s3d.spawn3d("bare_node");
	const rayOmitted = s3d.raycast({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: -1 });
	const rayFirstOmitted = s3d.raycastFirst({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: -1 });
	const physRayOmitted = p3d.raycast({ x: 0, y: 10, z: 0 }, { x: 0, y: -10, z: 0 });
	const physFirstOmitted = p3d.raycastFirst({ x: 0, y: 10, z: 0 }, { x: 0, y: -10, z: 0 });

	// 2. setLocalTransform and setEnabled.
	s3d.setLocalTransform("bare_node", { position: { x: 2, y: 3, z: 4 }, scale: { x: 2, y: 2, z: 2 } });
	s3d.setEnabled("crate", false);
	const disabledHit = s3d.raycastFirst({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: -1 });
	s3d.setEnabled("crate", true);

	// 3. Large finite quat & ray dir normalize in float64 without float32 overflow!
	const hugeQuatID = s3d.spawn3d("huge_quat", { rotation: { x: 0, y: 0, z: 0, w: 1e20 } });
	const hugeQuat = s3d.getLocalTransform(hugeQuatID).rotation;
	const hugeDirHit = s3d.raycastFirst({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: -1e20 });

	// 4. cameraLookAt with extreme float32 endpoints & up vector must stay finite (never poison cam.Rot).
	s3d.cameraSetPosition({ x: -3e38, y: 0, z: 0 });
	s3d.cameraLookAt({ x: 3e38, y: 0, z: 0 }, { x: 0, y: 1e20, z: 0 });
	const extremeCam = s3d.cameraGet();
	s3d.cameraSetPosition({ x: 0, y: 0, z: 5 });
	s3d.cameraLookAt({ x: 0, y: 0, z: -5 });
	const behindScreen = s3d.cameraWorldToScreen({ x: 0, y: 0, z: 20 }, 1280, 720);

	// 5. physics3d: applyImpulseAtPoint, applyForceAtPoint, wake sleeping body.
	p3d.applyImpulseAtPoint(sleeperID, { x: 4, y: 0, z: 0 }, { x: 0, y: 3, z: 0 });
	p3d.applyForceAtPoint(sleeperID, { x: 0, y: 20, z: 0 }, { x: 1, y: 2, z: 0 }, 0.5);
	const sleeperAfter = p3d.getBody(sleeperID);
	// Overflow on a locked axis is masked away, so these calls must succeed.
	p3d.applyImpulse(lockedID, { x: 1e38, y: 1, z: 0 });
	p3d.applyImpulseAtPoint(lockedID, { x: 0, y: 2, z: 0 }, { x: 3e38, y: 2, z: 10 });

	// 6. ECS dead entity reads & writes.
	const deadAlive = ecs.alive(deadRef);
	const deadHas = ecs.has(deadRef, "pos");
	const deadGet = ecs.get(deadRef, "pos");
	const deadDestroy = ecs.destroy(deadRef);

	// 7. Capture expected errors.
	const errs: Record<string, string> = {};
	const capture = (k: string, fn: () => void) => {
		try {
			fn();
			errs[k] = "OK";
		} catch (e: any) {
			errs[k] = String(e?.message ?? e);
		}
	};
	capture("ecsDeadSet", () => ecs.set(deadRef, "pos", { x: 1 }));
	capture("ecsDeadPatch", () => ecs.patch(deadRef, "pos", { x: 1 }));
	capture("ecsDeadRemove", () => ecs.remove(deadRef, "pos"));
	capture("ecsTooManyCodecs", () => ecs.query(new Array(65).fill("pos")));
	capture("ecsTooManyNodes", () => ecs.set(liveRef, "pos", { arr: new Array(2000).fill(1) }));
	capture("ecsExtraArgs", () => (ecs.query as any)(["pos"], [], []));
	capture("spawnExtraArgs", () => (s3d.spawn3d as any)("x", null, null));
	capture("rayExtraArgs", () => (s3d.raycast as any)({ x: 0, y: 0, z: 0 }, { x: 0, y: 0, z: -1 }, null, null));
	capture("lookAtExtraArgs", () => (s3d.cameraLookAt as any)({ x: 0, y: 0, z: 0 }, null, null));
	capture("physRayExtraArgs", () => (p3d.raycast as any)({ x: 0, y: 0, z: 0 }, { x: 0, y: 1, z: 0 }, null, null));
	capture("socketWhitespace", () => s3d.spawn3d("x", { parent: "crate", socket: "   " }));
	capture("socketOversize", () => s3d.spawn3d("x", { parent: "crate", socket: "a".repeat(70000) }));
	capture("worldSingular", () => s3d.setWorldTransform("singular_child", { position: { x: 1, y: 1, z: 1 } }));
	capture("worldSheared", () => s3d.setWorldTransform("shear_child", { euler: { x: 0, y: 0, z: Math.PI / 4 }, scale: { x: 1, y: 2, z: 1 } }));
	capture("worldOverflow", () => s3d.setWorldTransform("tiny_child", { position: { x: 1e38, y: 0, z: 0 } }));
	capture("physImpulseOverflow", () => p3d.applyImpulse(lightID, { x: 1e38, y: 0, z: 0 }));
	capture("physForceOverflow", () => p3d.applyForce(lightID, { x: 1e38, y: 0, z: 0 }, 1.0));
	capture("physAngularOverflow", () => p3d.applyAngularImpulse(lightID, { x: 1e38, y: 0, z: 0 }));
	capture("physTorqueOverflow", () => p3d.applyImpulseAtPoint(lightID, { x: 1e30, y: 0, z: 0 }, { x: 5, y: 1e30, z: 0 }));
	capture("physForceTorqueOverflow", () => p3d.applyForceAtPoint(lightID, { x: 1e30, y: 0, z: 0 }, { x: 5, y: 1e30, z: 0 }, 1.0));
	capture("physKinematicImpulse", () => p3d.applyImpulse(kinID, { x: 1, y: 0, z: 0 }));
	capture("physKinematicForce", () => p3d.applyForce(kinID, { x: 1, y: 0, z: 0 }, 0.1));
	capture("physExtremeRay", () => p3d.raycast({ x: -3e38, y: 0, z: 0 }, { x: 3e38, y: 0, z: 0 }));

	return {
		qOmittedCount: qOmitted.length,
		spawnedDefault,
		rayOmittedCount: rayOmitted.length,
		rayFirstNode: rayFirstOmitted?.nodeName,
		physRayOmittedCount: physRayOmitted.length,
		physFirstTag: physFirstOmitted?.bodyTag,
		disabledHit,
		hugeQuat,
		hugeDirNode: hugeDirHit?.nodeName,
		extremeCam,
		behindVisible: behindScreen.visible,
		sleeperSleeping: sleeperAfter?.sleeping,
		sleeperVel: sleeperAfter?.velocity,
		sleeperAngVel: sleeperAfter?.angularVelocity,
		deadAlive,
		deadHas,
		deadGet,
		deadDestroy,
		errs,
	};
}

export function getCamPos() {
	return s3d.cameraGet().position;
}

export function probeECS() {
	return ecs.codecs();
}
`,
		"wonly/mod.yaml": `manifestVersion: 1
id: mod.wonly
name: Write Only
version: 1.0.0
entry: mod.ts
capabilities: [ecs.write, scene3d.write, physics3d.force]
`,
		"wonly/mod.ts": `import * as ecs from "game/ecs";
import * as s3d from "game/scene3d";
import * as p3d from "game/physics3d";

export function checkReverseDenied() {
	const catchCap = (fn: () => void) => {
		try {
			fn();
			return null;
		} catch (e: any) {
			return { code: e.code, permission: e.permission, resource: e.resource };
		}
	};
	return {
		ecsRead: catchCap(() => ecs.query(["pos"])),
		sceneRead: catchCap(() => s3d.findNode("crate")),
		physQuery: catchCap(() => p3d.findBody("sleeper")),
	};
}
`,
	})

	var mgr *modding.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var opts modding.ManagerOptions
		modstd.AttachOptions(&opts, modstd.Bindings{
			ECS: &modstd.ECSBindings{World: w},
			Scene3D: &modstd.Scene3DBindings{
				Scene:        sc,
				ActiveCamera: func() *scene3d.Camera { return activeCam },
			},
			Physics3D: &modstd.Physics3DBindings{World: pw},
		})
		mgr = modding.NewManager(cx, opts)
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatal(err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})

	res, err := callMod(t, app, mgr, "mod.adv", "testSceneAndCam",
		modstd.FormatEntity(liveE), modstd.FormatEntity(deadE),
		sleeper.ID, light.ID, kin.ID, locked.ID)
	if err != nil {
		t.Fatalf("testSceneAndCam: %v", err)
	}
	obj := res.(map[string]any)
	if obj["disabledHit"] != nil || obj["hugeDirNode"] != "crate" || obj["behindVisible"] != false {
		t.Fatalf("scene checks = %#v", obj)
	}
	// Huge quat {0,0,0,1e20} must normalize to unit {0,0,0,1}, NOT {0,0,0,0}.
	hq := obj["hugeQuat"].(map[string]any)
	if qw, _ := asNum(hq["w"]); !near(qw, 1, 1e-4) {
		t.Fatalf("hugeQuat = %#v, want unit w=1", hq)
	}
	// Extreme cameraLookAt must keep finite unit cam.Rot.
	ec := obj["extremeCam"].(map[string]any)["rotation"].(map[string]any)
	for _, axis := range []string{"x", "y", "z", "w"} {
		v, _ := asNum(ec[axis])
		if math.IsNaN(v) || math.IsInf(v, 0) {
			t.Fatalf("extremeCam rotation poisoned with non-finite %s=%v", axis, v)
		}
	}
	// Sleeper woken and angular velocity imparted by off-center impulse/force.
	if obj["sleeperSleeping"] != false {
		t.Fatalf("sleeper should be awake, got sleeping=%v", obj["sleeperSleeping"])
	}
	if sleeper.AngVel == (physics3d.Vec3{}) || sleeper.Vel.X == 0 || sleeper.Vel.Y == 0 {
		t.Fatalf("sleeper Vel=%v AngVel=%v, want non-zero linear and angular velocity", sleeper.Vel, sleeper.AngVel)
	}
	// Overflowing impulse/force on light body must have rolled back Vel/AngVel/Sleeping cleanly!
	if light.Vel != (physics3d.Vec3{X: 1, Y: 2, Z: 3}) || light.AngVel != (physics3d.Vec3{}) || !light.Sleeping {
		t.Fatalf("light body corrupted after overflow rollback: Vel=%v AngVel=%v Sleeping=%v", light.Vel, light.AngVel, light.Sleeping)
	}
	// Overflow confined to locked axes is not an error: only the free linear Y part applies.
	if locked.Vel != (physics3d.Vec3{X: 0, Y: 3, Z: 0}) || locked.AngVel != (physics3d.Vec3{}) {
		t.Fatalf("locked body Vel=%v AngVel=%v, want {0 3 0} and no spin", locked.Vel, locked.AngVel)
	}
	// Failed setWorldTransform on tinyChild must not poison Local!
	if tinyChild.Local.Pos != (math3d.Vec3{X: 7, Y: 8, Z: 9}) {
		t.Fatalf("tinyChild Local poisoned after overflow: %+v", tinyChild.Local)
	}
	// Dead entity read semantics.
	if obj["deadAlive"] != false || obj["deadHas"] != false || obj["deadGet"] != nil || obj["deadDestroy"] != false {
		t.Fatalf("dead entity reads = %#v", obj)
	}
	// All expected error cases must have failed.
	for k, v := range obj["errs"].(map[string]any) {
		if v == "OK" {
			t.Errorf("expected adversarial case %q to fail, but succeeded", k)
		}
	}

	// ActiveCamera switches dynamically to cam2.
	activeCam = cam2
	camPosRes, err := callMod(t, app, mgr, "mod.adv", "getCamPos")
	if err != nil {
		t.Fatalf("getCamPos: %v", err)
	}
	if cxPos, _ := asNum(camPosRes.(map[string]any)["x"]); !near(cxPos, 10, 1e-4) {
		t.Fatalf("ActiveCamera pos.x = %v, want 10", cxPos)
	}

	// Reverse permissions: write-only mod denied read/query capabilities.
	revRes, err := callMod(t, app, mgr, "mod.wonly", "checkReverseDenied")
	if err != nil {
		t.Fatalf("checkReverseDenied: %v", err)
	}
	revMap := revRes.(map[string]any)
	for key, wantCap := range map[string]string{
		"ecsRead":   modstd.CapECSRead,
		"sceneRead": modstd.CapScene3DRead,
		"physQuery": modstd.CapPhysics3DQuery,
	} {
		entry := revMap[key].(map[string]any)
		if entry["code"] != string(core.CodeAccessDenied) || entry["permission"] != wantCap {
			t.Fatalf("reverse %s = %#v, want ACCESS_DENIED for %s", key, entry, wantCap)
		}
	}

	// Disposed ECS world fails cleanly.
	w.Dispose()
	if _, err := callMod(t, app, mgr, "mod.adv", "probeECS"); err == nil {
		t.Fatal("expected error calling ecs.codecs on disposed world")
	}
}
