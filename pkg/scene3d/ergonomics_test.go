package scene3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestNodeClone(t *testing.T) {
	var nilNode *scene3d.Node
	if nilNode.Clone(true) != nil || nilNode.Clone(false) != nil {
		t.Fatal("Clone on nil node must return nil")
	}

	sc := scene3d.NewScene()
	root := scene3d.NewNode("hero")
	root.SetPosition(math3d.Vec3{X: 1, Y: 2, Z: 3})
	root.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(30)))
	root.SetScale(math3d.Vec3{X: 2, Y: 2, Z: 2})
	root.Layer = 1 << 3
	root.LocalBounds = unitBox()
	root.SkipFrustumCull = true
	root.RenderOrder = 42
	root.AddTag("player")
	root.UserData = "meta"
	root.SetAttachment("hp", 100)
	called := 0
	root.OnBeforeRender = func(*scene3d.Camera) { called++ }

	handSock := root.DefineSocket("hand_r", math3d.Transform{
		Pos:   math3d.Vec3{X: 0.5, Y: 1.0, Z: 0},
		Rot:   math3d.QuatIdentity(),
		Scale: math3d.Vec3One(),
	})
	sword := scene3d.NewNode("sword")
	sword.RenderOrder = -7
	sword.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -1})
	sword.SetLocalBounds(unitBox())
	if err := root.Attach("hand_r", sword); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if err := sc.Add(root); err != nil {
		t.Fatalf("Add: %v", err)
	}
	sc.UpdateTransforms()
	sc.SyncBVH()

	// Shallow clone copies fields without children or scene membership.
	shallow := root.Clone(false)
	if shallow == root || shallow.Parent() != nil || shallow.ID() != 0 {
		t.Fatalf("shallow clone must be detached: parent=%v id=%d", shallow.Parent(), shallow.ID())
	}
	if len(shallow.Children()) != 0 {
		t.Fatalf("shallow clone has %d children, want 0", len(shallow.Children()))
	}
	if !shallow.IsDirty() {
		t.Fatal("shallow clone must start dirty")
	}
	if shallow.Name != root.Name || shallow.Local != root.Local || shallow.Layer != root.Layer ||
		!shallow.SkipFrustumCull || shallow.RenderOrder != 42 || shallow.UserData != "meta" || shallow.OnBeforeRender == nil {
		t.Fatalf("shallow clone missed fields: %+v", shallow)
	}
	shallow.AddTag("cloned_only")
	if root.HasTag("cloned_only") {
		t.Fatal("shallow clone aliased Tags slice")
	}
	shallow.SetAttachment("hp", 50)
	if v, _ := scene3d.AttachmentAs[int](root, "hp"); v != 100 {
		t.Fatalf("shallow clone aliased Attachments map: root hp = %d", v)
	}
	shallow.OnBeforeRender(nil)
	if called != 1 {
		t.Fatalf("shallow clone OnBeforeRender called = %d, want 1", called)
	}

	// Recursive clone copies deep subtree and remaps sockets without aliasing source BVH/nodes.
	deep := root.Clone(true)
	if deep.Parent() != nil || deep.ID() != 0 {
		t.Fatalf("deep clone must be detached: parent=%v id=%d", deep.Parent(), deep.ID())
	}
	clonedSock := deep.Socket("hand_r")
	if clonedSock == nil || clonedSock == handSock || clonedSock.Parent() != deep {
		t.Fatalf("deep clone socket not remapped independently: got=%p orig=%p", clonedSock, handSock)
	}
	clonedSword := deep.FindByName("sword")
	if clonedSword == nil || clonedSword == sword || clonedSword.Parent() != clonedSock || clonedSword.ID() != 0 {
		t.Fatalf("deep clone sword not independent: got=%p orig=%p id=%d", clonedSword, sword, clonedSword.ID())
	}
	if deep.RenderOrder != 42 || clonedSword.RenderOrder != -7 {
		t.Fatalf("deep clone RenderOrder = root:%d sword:%d, want 42/-7", deep.RenderOrder, clonedSword.RenderOrder)
	}

	// Mutating deep clone must not affect source node transforms or source scene BVH.
	origSwordPos := sword.WorldTransform().Pos
	deep.SetPosition(math3d.Vec3{X: 100, Y: 0, Z: 0})
	if !sword.WorldTransform().Pos.ApproxEqual(origSwordPos, eps) {
		t.Fatalf("mutating clone affected source sword world pos: %v vs %v", sword.WorldTransform().Pos, origSwordPos)
	}
	if got := sc.QueryAABB(math3d.AABB{
		Min: math3d.Vec3{X: 90, Y: -10, Z: -10},
		Max: math3d.Vec3{X: 110, Y: 10, Z: 10},
	}); len(got) != 0 {
		t.Fatalf("source scene BVH unexpectedly contains cloned nodes: %v", got)
	}

	// Cloned subtree can be added into a new scene cleanly.
	sc2 := scene3d.NewScene()
	if err := sc2.Add(deep); err != nil {
		t.Fatalf("sc2.Add(deep): %v", err)
	}
	if deep.ID() == 0 || clonedSword.ID() == 0 {
		t.Fatalf("cloned subtree did not receive scene IDs: deep=%d sword=%d", deep.ID(), clonedSword.ID())
	}
}

func TestNodeLookAt(t *testing.T) {
	// Root node matches Camera.LookAt convention (-Z forward toward target).
	root := scene3d.NewNode("root")
	root.SetPosition(math3d.Vec3{X: 2, Y: 3, Z: 5})
	target := math3d.Vec3{X: -4, Y: 1, Z: -7}
	root.LookAt(target, math3d.Vec3Up())

	cam := scene3d.NewPerspectiveCamera(root.Local.Pos, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(target, math3d.Vec3Up())
	if !root.Local.Rot.ApproxEqual(cam.Rot, eps) {
		t.Fatalf("root LookAt rot = %v, want camera LookAt rot %v", root.Local.Rot, cam.Rot)
	}
	wantFwd := target.Sub(root.Local.Pos).Norm()
	gotFwd := root.LocalDirToWorld(math3d.Vec3Forward()).Norm()
	if !gotFwd.ApproxEqual(wantFwd, eps) {
		t.Fatalf("root world forward = %v, want %v", gotFwd, wantFwd)
	}

	// Rotated + translated + non-uniformly scaled + mirrored parent hierarchies.
	cases := []struct {
		name        string
		parentPos   math3d.Vec3
		parentRot   math3d.Quat
		parentScale math3d.Vec3
		childPos    math3d.Vec3
		childScale  math3d.Vec3
		target      math3d.Vec3
		up          math3d.Vec3
	}{
		{
			name:        "rotated_translated_parent",
			parentPos:   math3d.Vec3{X: 3, Y: -2, Z: 4},
			parentRot:   math3d.QuatFromEuler(math3d.DegToRad(25), math3d.DegToRad(-60), math3d.DegToRad(15)),
			parentScale: math3d.Vec3One(),
			childPos:    math3d.Vec3{X: 1, Y: 2, Z: -1},
			childScale:  math3d.Vec3One(),
			target:      math3d.Vec3{X: -5, Y: 6, Z: -10},
			up:          math3d.Vec3Up(),
		},
		{
			name:        "non_uniform_scaled_rotated_parent",
			parentPos:   math3d.Vec3{X: -2, Y: 1, Z: 3},
			parentRot:   math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Y: 2, Z: -1}.Norm(), math3d.DegToRad(50)),
			parentScale: math3d.Vec3{X: 3, Y: 0.5, Z: 2},
			childPos:    math3d.Vec3{X: 0.5, Y: -1, Z: 0.75},
			childScale:  math3d.Vec3{X: 2, Y: 1, Z: 3},
			target:      math3d.Vec3{X: 7, Y: 4, Z: -8},
			up:          math3d.Vec3Up(),
		},
		{
			name:        "mirrored_x_parent",
			parentPos:   math3d.Vec3{X: 1, Y: 0, Z: 2},
			parentRot:   math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(35)),
			parentScale: math3d.Vec3{X: -2, Y: 1.5, Z: 1},
			childPos:    math3d.Vec3{X: 1, Y: 1, Z: -1},
			childScale:  math3d.Vec3One(),
			target:      math3d.Vec3{X: 6, Y: -2, Z: -5},
			up:          math3d.Vec3Up(),
		},
		{
			name:        "triple_mirrored_parent",
			parentPos:   math3d.Vec3{X: 0, Y: 2, Z: -1},
			parentRot:   math3d.QuatFromEuler(math3d.DegToRad(-40), math3d.DegToRad(110), math3d.DegToRad(20)),
			parentScale: math3d.Vec3{X: -1.5, Y: -2, Z: -0.75},
			childPos:    math3d.Vec3{X: -0.5, Y: 0.5, Z: 1},
			childScale:  math3d.Vec3One(),
			target:      math3d.Vec3{X: -8, Y: 3, Z: 4},
			up:          math3d.Vec3Up(),
		},
		{
			name:        "collinear_up_looking_straight_up",
			parentPos:   math3d.Vec3{X: 0, Y: 0, Z: 0},
			parentRot:   math3d.QuatFromAxisAngle(math3d.Vec3Right(), math3d.DegToRad(30)),
			parentScale: math3d.Vec3{X: 2, Y: 1, Z: 1},
			childPos:    math3d.Vec3{X: 0, Y: 0, Z: 0},
			childScale:  math3d.Vec3One(),
			target:      math3d.Vec3{X: 0, Y: 10, Z: 0},
			up:          math3d.Vec3Up(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := scene3d.NewNode("parent")
			parent.SetPosition(tc.parentPos)
			parent.SetRotation(tc.parentRot)
			parent.SetScale(tc.parentScale)

			child := scene3d.NewNode("child")
			child.SetPosition(tc.childPos)
			child.SetScale(tc.childScale)
			_ = parent.AddChild(child)

			child.LookAt(tc.target, tc.up)
			if math.IsNaN(float64(child.Local.Rot.X)) || math.IsNaN(float64(child.Local.Rot.W)) {
				t.Fatalf("LookAt produced NaN rotation: %v", child.Local.Rot)
			}
			worldPos := child.LocalToWorld(math3d.Vec3Zero())
			wantDir := tc.target.Sub(worldPos).Norm()
			gotDir := child.LocalDirToWorld(math3d.Vec3Forward()).Norm()
			if !gotDir.ApproxEqual(wantDir, 1e-3) {
				t.Fatalf("world forward = %v, want %v (dot=%v)", gotDir, wantDir, gotDir.Dot(wantDir))
			}
		})
	}

	// Degenerate inputs must leave rotation unchanged without NaN.
	var nilN *scene3d.Node
	nilN.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	origRot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(42))
	n := scene3d.NewNode("guard")
	n.SetPosition(math3d.Vec3{X: 1, Y: 2, Z: 3})
	n.SetRotation(origRot)

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	n.LookAt(n.Local.Pos, math3d.Vec3Up()) // target == worldPos
	n.LookAt(math3d.Vec3{X: nan, Y: 0, Z: 0}, math3d.Vec3Up())
	n.LookAt(math3d.Vec3{X: inf, Y: 0, Z: 0}, math3d.Vec3Up())
	n.LookAt(math3d.Vec3Zero(), math3d.Vec3{X: 0, Y: nan, Z: 0})
	if !n.Local.Rot.ApproxEqual(origRot, eps) {
		t.Fatalf("degenerate LookAt mutated rotation: got %v, want %v", n.Local.Rot, origRot)
	}

	// Singular (zero-scale) parent leaves rotation unchanged.
	singularParent := scene3d.NewNode("singular")
	singularParent.SetScale(math3d.Vec3{X: 0, Y: 1, Z: 1})
	_ = singularParent.AddChild(n)
	n.LookAt(math3d.Vec3{X: 10, Y: 0, Z: -10}, math3d.Vec3Up())
	if !n.Local.Rot.ApproxEqual(origRot, eps) {
		t.Fatalf("LookAt under singular parent mutated rotation: got %v, want %v", n.Local.Rot, origRot)
	}

	// LookAt recovers cleanly when Local.Rot was previously corrupted (NaN or zero quaternion).
	corrupt := scene3d.NewNode("corrupt")
	corrupt.SetPosition(math3d.Vec3{X: 0, Y: 1, Z: 5})
	corrupt.SetRotation(math3d.Quat{X: nan, Y: nan, Z: nan, W: nan})
	corrupt.LookAt(math3d.Vec3{X: 0, Y: 1, Z: -5}, math3d.Vec3Up())
	if math.IsNaN(float64(corrupt.Local.Rot.X)) || math.IsNaN(float64(corrupt.Local.Rot.W)) {
		t.Fatalf("LookAt failed to recover from NaN Local.Rot: %v", corrupt.Local.Rot)
	}
	if got := corrupt.LocalDirToWorld(math3d.Vec3Forward()).Norm(); !got.ApproxEqual(math3d.Vec3Forward(), eps) {
		t.Fatalf("recovered LookAt forward = %v, want (0,0,-1)", got)
	}

	// Large parent scale (>= 1e6) is handled without normDir64 rejecting the inverse-transformed direction.
	hugeParent := scene3d.NewNode("hugeParent")
	hugeParent.SetScale(math3d.Vec3{X: 1e6, Y: 1e6, Z: 1e6})
	hugeChild := scene3d.NewNode("hugeChild")
	hugeChild.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: 0})
	_ = hugeParent.AddChild(hugeChild)
	hugeChild.LookAt(math3d.Vec3{X: 1e6, Y: 0, Z: 0}, math3d.Vec3Up())
	if got := hugeChild.LocalDirToWorld(math3d.Vec3Forward()).Norm(); !got.ApproxEqual(math3d.Vec3Right(), 1e-3) {
		t.Fatalf("LookAt under 1e6 parent scale forward = %v, want (1,0,0)", got)
	}
}

func TestNodeLocalWorldConversion(t *testing.T) {
	var nilN *scene3d.Node
	p := math3d.Vec3{X: 1, Y: 2, Z: 3}
	if nilN.LocalToWorld(p) != p || nilN.WorldToLocal(p) != p ||
		nilN.LocalDirToWorld(p) != p || nilN.WorldDirToLocal(p) != p {
		t.Fatal("nil Node conversions should return input unchanged")
	}

	parent := scene3d.NewNode("parent")
	parent.SetPosition(math3d.Vec3{X: 10, Y: -3, Z: 5})
	parent.SetRotation(math3d.QuatFromEuler(math3d.DegToRad(20), math3d.DegToRad(45), math3d.DegToRad(-15)))
	parent.SetScale(math3d.Vec3{X: -2, Y: 3, Z: 0.5})

	child := scene3d.NewNode("child")
	child.SetPosition(math3d.Vec3{X: 1.5, Y: -2, Z: 4})
	child.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Right(), math3d.DegToRad(35)))
	child.SetScale(math3d.Vec3{X: 1.2, Y: 0.8, Z: 2.5})
	_ = parent.AddChild(child)

	localPt := math3d.Vec3{X: 2.5, Y: -1.25, Z: 3.75}
	worldPt := child.LocalToWorld(localPt)
	roundPt := child.WorldToLocal(worldPt)
	if !roundPt.ApproxEqual(localPt, 1e-3) {
		t.Fatalf("WorldToLocal(LocalToWorld(%v)) = %v", localPt, roundPt)
	}

	// Direction ignores translation.
	localDir := math3d.Vec3{X: 0.5, Y: -1, Z: 2}
	worldDir := child.LocalDirToWorld(localDir)
	wantDir := child.LocalToWorld(localDir).Sub(child.LocalToWorld(math3d.Vec3Zero()))
	if !worldDir.ApproxEqual(wantDir, 1e-3) {
		t.Fatalf("LocalDirToWorld = %v, want %v", worldDir, wantDir)
	}
	if roundDir := child.WorldDirToLocal(worldDir); !roundDir.ApproxEqual(localDir, 1e-3) {
		t.Fatalf("WorldDirToLocal(LocalDirToWorld(%v)) = %v", localDir, roundDir)
	}

	// Singular (zero-scale) matrix returns zero without NaN.
	zeroNode := scene3d.NewNode("zero")
	zeroNode.SetScale(math3d.Vec3{X: 0, Y: 1, Z: 1})
	if got := zeroNode.WorldToLocal(p); got != math3d.Vec3Zero() {
		t.Fatalf("WorldToLocal on singular node = %v, want zero", got)
	}
	if got := zeroNode.WorldDirToLocal(p); got != math3d.Vec3Zero() {
		t.Fatalf("WorldDirToLocal on singular node = %v, want zero", got)
	}
}

func TestWalkVisible(t *testing.T) {
	sc := scene3d.NewScene()
	a := scene3d.NewNode("a")
	a1 := scene3d.NewNode("a1")
	_ = a.AddChild(a1)

	hidden := scene3d.NewNode("hidden")
	hidden.Visible = false
	hiddenChild := scene3d.NewNode("hiddenChild")
	_ = hidden.AddChild(hiddenChild)

	disabled := scene3d.NewNode("disabled")
	disabled.Enabled = false
	disabledChild := scene3d.NewNode("disabledChild")
	_ = disabled.AddChild(disabledChild)

	b := scene3d.NewNode("b")

	_ = sc.Add(a)
	_ = sc.Add(hidden)
	_ = sc.Add(disabled)
	_ = sc.Add(b)

	var got []string
	sc.WalkVisible(func(n *scene3d.Node) bool {
		got = append(got, n.Name)
		return true
	})
	want := []string{"root", "a", "a1", "b"}
	if len(got) != len(want) {
		t.Fatalf("WalkVisible = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("WalkVisible[%d] = %q, want %q (all=%v)", i, got[i], want[i], got)
		}
	}

	// Early stop terminates traversal immediately.
	got = got[:0]
	sc.WalkVisible(func(n *scene3d.Node) bool {
		got = append(got, n.Name)
		return n.Name != "a"
	})
	if len(got) != 2 || got[0] != "root" || got[1] != "a" {
		t.Fatalf("WalkVisible early stop = %v, want [root a]", got)
	}

	// Nil receiver / nil callback safety.
	var nilScene *scene3d.Scene
	nilScene.WalkVisible(func(*scene3d.Node) bool { t.Fatal("must not call"); return true })
	sc.WalkVisible(nil)
}

func TestSkipFrustumCullAndLayerQueries(t *testing.T) {
	const (
		layerWorld uint32 = 1 << 0
		layerFX    uint32 = 1 << 1
		layerUI    uint32 = 1 << 2
	)
	sc := scene3d.NewScene()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, math3d.DegToRad(60), 1, 0.1, 50)
	frustum := cam.Frustum()

	// Normal node inside frustum (layerWorld).
	inFrustum := scene3d.NewNode("inFrustum")
	inFrustum.Layer = layerWorld
	inFrustum.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -5})
	inFrustum.SetLocalBounds(unitBox())

	// Normal node outside frustum (behind camera).
	behind := scene3d.NewNode("behind")
	behind.Layer = layerWorld
	behind.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: 25})
	behind.SetLocalBounds(unitBox())

	// SkipFrustumCull node with EMPTY bounds (e.g. sky dome / procedural).
	skyEmpty := scene3d.NewNode("skyEmpty")
	skyEmpty.Layer = layerFX
	skyEmpty.SkipFrustumCull = true

	// SkipFrustumCull node with off-frustum bounds (far behind camera).
	displacedOff := scene3d.NewNode("displacedOff")
	displacedOff.Layer = layerUI
	displacedOff.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: 100})
	displacedOff.SetLocalBounds(unitBox())
	displacedOff.SkipFrustumCull = true

	// SkipFrustumCull node with bounds INSIDE frustum (must not be duplicated!).
	skipInside := scene3d.NewNode("skipInside")
	skipInside.Layer = layerWorld
	skipInside.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -3})
	skipInside.SetLocalBounds(unitBox())
	skipInside.SkipFrustumCull = true

	// Hidden SkipFrustumCull node (must still be excluded!).
	hiddenSkip := scene3d.NewNode("hiddenSkip")
	hiddenSkip.Layer = layerWorld
	hiddenSkip.Visible = false
	hiddenSkip.SkipFrustumCull = true

	for _, n := range []*scene3d.Node{inFrustum, behind, skyEmpty, displacedOff, skipInside, hiddenSkip} {
		_ = sc.Add(n)
	}
	sc.UpdateTransforms()

	all := sc.CullFrustum(frustum)
	counts := map[*scene3d.Node]int{}
	for _, n := range all {
		counts[n]++
	}
	for _, want := range []*scene3d.Node{inFrustum, skyEmpty, displacedOff, skipInside} {
		if counts[want] != 1 {
			t.Fatalf("CullFrustum count for %s = %d, want 1", want.Name, counts[want])
		}
	}
	if counts[behind] != 0 || counts[hiddenSkip] != 0 {
		t.Fatalf("unexpected culled/hidden nodes in CullFrustum: behind=%d hidden=%d", counts[behind], counts[hiddenSkip])
	}

	// CullFrustumLayer filters both BVH hits and SkipFrustumCull nodes.
	fxOnly := sc.CullFrustumLayer(frustum, layerFX)
	if len(fxOnly) != 1 || fxOnly[0] != skyEmpty {
		t.Fatalf("CullFrustumLayer(layerFX) = %v, want [skyEmpty]", fxOnly)
	}
	worldOnly := sc.CullFrustumLayer(frustum, layerWorld)
	if len(worldOnly) != 2 {
		t.Fatalf("CullFrustumLayer(layerWorld) len = %d, want 2 (%v)", len(worldOnly), worldOnly)
	}
	if zeroMask := sc.CullFrustumLayer(frustum, 0); len(zeroMask) != 0 {
		t.Fatalf("CullFrustumLayer(0) = %v, want empty", zeroMask)
	}

	// SetSkipFrustumCull(false) immediately stops bypassing frustum culling.
	displacedOff.SetSkipFrustumCull(false)
	if uiOnly := sc.CullFrustumLayer(frustum, layerUI); len(uiOnly) != 0 {
		t.Fatalf("CullFrustumLayer(layerUI) after SetSkipFrustumCull(false) = %v, want empty", uiOnly)
	}
	// Direct field toggle + UpdateTransforms re-registers it.
	displacedOff.SkipFrustumCull = true
	sc.UpdateTransforms()
	if uiOnly := sc.CullFrustumLayer(frustum, layerUI); len(uiOnly) != 1 || uiOnly[0] != displacedOff {
		t.Fatalf("CullFrustumLayer(layerUI) after UpdateTransforms = %v, want [displacedOff]", uiOnly)
	}

	// QueryAABBLayer and QuerySphereLayer.
	inFX := scene3d.NewNode("inFX")
	inFX.Layer = layerFX
	inFX.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -5})
	inFX.SetLocalBounds(unitBox())
	_ = sc.Add(inFX)
	sc.UpdateTransforms()

	box := math3d.AABB{Min: math3d.Vec3{X: -2, Y: -2, Z: -7}, Max: math3d.Vec3{X: 2, Y: 2, Z: -4}}
	if got := sc.QueryAABBLayer(box, layerFX); len(got) != 1 || got[0] != inFX {
		t.Fatalf("QueryAABBLayer(layerFX) = %v, want [inFX]", got)
	}
	if got := sc.QueryAABBLayer(box, layerWorld); len(got) != 1 || got[0] != inFrustum {
		t.Fatalf("QueryAABBLayer(layerWorld) = %v, want [inFrustum]", got)
	}
	if got := sc.QueryAABBLayer(box, layerWorld|layerFX); len(got) != 2 {
		t.Fatalf("QueryAABBLayer(layerWorld|layerFX) len = %d, want 2", len(got))
	}
	if got := sc.QueryAABBLayer(box, 0); len(got) != 0 {
		t.Fatalf("QueryAABBLayer(0) = %v, want empty", got)
	}

	sphere := math3d.Sphere{Center: math3d.Vec3{X: 0, Y: 0, Z: -5}, Radius: 1.0}
	if got := sc.QuerySphereLayer(sphere, layerFX); len(got) != 1 || got[0] != inFX {
		t.Fatalf("QuerySphereLayer(layerFX) = %v, want [inFX]", got)
	}
	if got := sc.QuerySphereLayer(sphere, layerWorld); len(got) != 1 || got[0] != inFrustum {
		t.Fatalf("QuerySphereLayer(layerWorld) = %v, want [inFrustum]", got)
	}
	if got := sc.QuerySphereLayer(sphere, 0); len(got) != 0 {
		t.Fatalf("QuerySphereLayer(0) = %v, want empty", got)
	}

	// Steady-state zero allocations for *Into variants.
	buf := make([]*scene3d.Node, 0, 16)
	buf = sc.CullFrustumLayerInto(frustum, scene3d.LayerAll, buf[:0])
	if allocs := testing.AllocsPerRun(20, func() {
		buf = sc.CullFrustumLayerInto(frustum, scene3d.LayerAll, buf[:0])
	}); allocs != 0 {
		t.Fatalf("CullFrustumLayerInto allocated %v times/op, want 0", allocs)
	}
	buf = sc.QueryAABBLayerInto(box, layerWorld|layerFX, buf[:0])
	if allocs := testing.AllocsPerRun(20, func() {
		buf = sc.QueryAABBLayerInto(box, layerWorld|layerFX, buf[:0])
	}); allocs != 0 {
		t.Fatalf("QueryAABBLayerInto allocated %v times/op, want 0", allocs)
	}
	buf = sc.QuerySphereLayerInto(sphere, layerWorld|layerFX, buf[:0])
	if allocs := testing.AllocsPerRun(20, func() {
		buf = sc.QuerySphereLayerInto(sphere, layerWorld|layerFX, buf[:0])
	}); allocs != 0 {
		t.Fatalf("QuerySphereLayerInto allocated %v times/op, want 0", allocs)
	}
}

func TestCameraLayerMaskAndOpticalZoom(t *testing.T) {
	// Zero-value and nil Camera LayerMask defaults to LayerAll.
	var nilCam *scene3d.Camera
	if nilCam.EffectiveLayerMask() != scene3d.LayerAll {
		t.Fatalf("nil Camera EffectiveLayerMask = %#x, want LayerAll", nilCam.EffectiveLayerMask())
	}
	var zeroCam scene3d.Camera
	if zeroCam.EffectiveLayerMask() != scene3d.LayerAll {
		t.Fatalf("zero Camera EffectiveLayerMask = %#x, want LayerAll", zeroCam.EffectiveLayerMask())
	}
	pCam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
	if pCam.LayerMask != scene3d.LayerAll || pCam.EffectiveLayerMask() != scene3d.LayerAll {
		t.Fatalf("NewPerspectiveCamera LayerMask = %#x, want LayerAll", pCam.LayerMask)
	}
	pCam.LayerMask = 1 << 4
	if pCam.EffectiveLayerMask() != 1<<4 {
		t.Fatalf("explicit LayerMask = %#x, want 0x10", pCam.EffectiveLayerMask())
	}

	// StereoCamera propagates LayerMask.
	stereo := scene3d.NewStereoCamera()
	stereo.Update(pCam)
	if stereo.Left.LayerMask != 1<<4 || stereo.Right.LayerMask != 1<<4 {
		t.Fatalf("StereoCamera did not propagate LayerMask: left=%#x right=%#x", stereo.Left.LayerMask, stereo.Right.LayerMask)
	}

	// Non-positive and non-finite Zoom falls back to 1 (bit-for-bit identical to Zoom=0).
	basePersp := scene3d.PerspectiveProjection(math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
	baseMat := basePersp.Matrix()
	for _, bad := range []float32{0, -1, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		if got := basePersp.WithZoom(bad).Matrix(); got != baseMat {
			t.Fatalf("Zoom=%v changed projection matrix:\ngot  %v\nwant %v", bad, got, baseMat)
		}
	}

	// Perspective optical zoom scales tanHalfX/tanHalfY by 1/zoom (standard-Z and reversed-Z).
	for _, revZ := range []bool{false, true} {
		p1 := scene3d.PerspectiveProjection(math3d.DegToRad(60), 1.5, 0.5, 200).WithReversedZ(revZ)
		p2 := p1.WithZoom(2.0)
		m1, m2 := p1.Matrix(), p2.Matrix()
		if !math3d.ApproxEqual(m2[0], m1[0]*2, eps) || !math3d.ApproxEqual(m2[5], m1[5]*2, eps) {
			t.Fatalf("revZ=%v perspective Zoom=2 did not double focal scales: m1=(%v,%v) m2=(%v,%v)", revZ, m1[0], m1[5], m2[0], m2[5])
		}
		if !math3d.ApproxEqual(m2[10], m1[10], eps) || !math3d.ApproxEqual(m2[14], m1[14], eps) {
			t.Fatalf("revZ=%v perspective Zoom=2 altered depth terms", revZ)
		}

		// ScreenRay & WorldToScreen round-trip under Zoom + Region + Jitter.
		cam := &scene3d.Camera{
			Pos:        math3d.Vec3{X: 0, Y: 1, Z: 10},
			Rot:        math3d.QuatIdentity(),
			Projection: p2,
		}
		cam.Projection.Region = scene3d.ProjectionRegion{MinX: 0.2, MinY: 0.1, MaxX: 0.8, MaxY: 0.9}
		cam.Projection.Jitter = scene3d.ProjectionJitterFromPixels(0.25, -0.5, 640, 480)
		worldPt := math3d.Vec3{X: 0.5, Y: 1.2, Z: 2}
		scr, depth, vis := cam.WorldToScreen(worldPt, 640, 480)
		if !vis || !(depth >= 0) || !(depth <= 1) {
			t.Fatalf("revZ=%v WorldToScreen(%v) = (%v, %v, %v)", revZ, worldPt, scr, depth, vis)
		}
		ray := cam.ScreenRay(scr.X, scr.Y, 640, 480)
		// Ray must pass through worldPt.
		tRay := worldPt.Sub(ray.Origin).Dot(ray.Dir)
		closest := ray.At(tRay)
		if !closest.ApproxEqual(worldPt, 1e-2) {
			t.Fatalf("revZ=%v zoomed ScreenRay missed worldPt: closest=%v want=%v", revZ, closest, worldPt)
		}
		// Frustum must contain worldPt and reject a point outside the 2x narrowed FOV.
		fr := cam.Frustum()
		if !fr.ContainsPoint(worldPt) {
			t.Fatalf("revZ=%v zoomed Frustum rejected visible worldPt", revZ)
		}
		outsideZoomed := math3d.Vec3{X: 5.5, Y: 1, Z: 2} // inside unzoomed 60deg FOV, outside 2x zoomed FOV
		if fr.ContainsPoint(outsideZoomed) {
			t.Fatalf("revZ=%v zoomed Frustum unexpectedly accepted point outside narrowed FOV", revZ)
		}
	}

	// Orthographic optical zoom halves visible width and height.
	for _, revZ := range []bool{false, true} {
		o1 := scene3d.OrthographicProjection(10, 2, 0.1, 100).WithReversedZ(revZ)
		o2 := o1.WithZoom(2.5)
		m1, m2 := o1.Matrix(), o2.Matrix()
		if !math3d.ApproxEqual(m2[0], m1[0]*2.5, eps) || !math3d.ApproxEqual(m2[5], m1[5]*2.5, eps) {
			t.Fatalf("revZ=%v ortho Zoom=2.5 scales: m1=(%v,%v) m2=(%v,%v)", revZ, m1[0], m1[5], m2[0], m2[5])
		}
	}

	// Projection.Lerp blends Zoom smoothly and leaves Zoom=0 when both endpoints omit Zoom.
	za := scene3d.PerspectiveProjection(math3d.DegToRad(60), 1, 0.1, 100).WithZoom(1)
	zb := scene3d.PerspectiveProjection(math3d.DegToRad(60), 1, 0.1, 100).WithZoom(3)
	if mid := za.Lerp(zb, 0.5); !math3d.ApproxEqual(mid.Zoom, 2, eps) {
		t.Fatalf("Lerp Zoom(1, 3, 0.5) = %v, want 2", mid.Zoom)
	}
}

func TestAsymmetricOrthographicProjection(t *testing.T) {
	// Asymmetric bounds [2, 10] x [-1, 7] centered at (6, 3) with span 8x8.
	for _, revZ := range []bool{false, true} {
		proj := scene3d.AsymmetricOrthographicProjection(2, 10, -1, 7, 1, 51)
		if revZ {
			proj = scene3d.AsymmetricOrthographicReversedProjection(2, 10, -1, 7, 1, 51)
		}
		cam := &scene3d.Camera{
			Pos:        math3d.Vec3Zero(),
			Rot:        math3d.QuatIdentity(),
			Projection: proj,
		}

		// Center of window (6, 3, -26) maps to screen center (320, 240) and mid depth 0.5.
		scr, depth, vis := cam.WorldToScreen(math3d.Vec3{X: 6, Y: 3, Z: -26}, 640, 480)
		if !vis || !math3d.ApproxEqual(scr.X, 320, 1e-2) || !math3d.ApproxEqual(scr.Y, 240, 1e-2) || !math3d.ApproxEqual(depth, 0.5, 1e-3) {
			t.Fatalf("revZ=%v center WorldToScreen = (%v, %v, %v), want (320, 240, 0.5, true)", revZ, scr, depth, vis)
		}

		// Left-bottom-near corner (2, -1, -1) -> (0, 480) with depth 0 (or 1 for revZ).
		scrLB, dLB, visLB := cam.WorldToScreen(math3d.Vec3{X: 2, Y: -1, Z: -1}, 640, 480)
		wantNearD := float32(0)
		if revZ {
			wantNearD = 1
		}
		if !visLB || !math3d.ApproxEqual(scrLB.X, 0, 1e-2) || !math3d.ApproxEqual(scrLB.Y, 480, 1e-2) || !math3d.ApproxEqual(dLB, wantNearD, 1e-3) {
			t.Fatalf("revZ=%v LB-near WorldToScreen = (%v, %v, %v)", revZ, scrLB, dLB, visLB)
		}

		// Zoom=2 zooms around window center (6, 3) to [4, 8] x [1, 5].
		zoomCam := *cam
		zoomCam.Projection.Zoom = 2
		// Center stays at screen center.
		zCenter, _, zVis := zoomCam.WorldToScreen(math3d.Vec3{X: 6, Y: 3, Z: -10}, 640, 480)
		if !zVis || !math3d.ApproxEqual(zCenter.X, 320, 1e-2) || !math3d.ApproxEqual(zCenter.Y, 240, 1e-2) {
			t.Fatalf("revZ=%v zoomed ortho center = (%v, %v), want (320, 240, true)", revZ, zCenter, zVis)
		}
		// Point (3, 3, -10) was inside [2,10] but is outside zoomed [4,8].
		if _, _, visOut := zoomCam.WorldToScreen(math3d.Vec3{X: 3, Y: 3, Z: -10}, 640, 480); visOut {
			t.Fatalf("revZ=%v zoomed ortho should exclude x=3 outside [4,8]", revZ)
		}
		// Point (4, 1, -10) is the bottom-left corner of zoomed [4,8]x[1,5].
		zLB, _, zLBVis := zoomCam.WorldToScreen(math3d.Vec3{X: 4, Y: 1, Z: -10}, 640, 480)
		if !zLBVis || !math3d.ApproxEqual(zLB.X, 0, 1e-2) || !math3d.ApproxEqual(zLB.Y, 480, 1e-2) {
			t.Fatalf("revZ=%v zoomed ortho LB = (%v, %v), want (0, 480, true)", revZ, zLB, zLBVis)
		}

		// ScreenRay round-trip with Zoom + Region + Jitter.
		zoomCam.Projection.Region = scene3d.ProjectionRegion{MinX: 0.25, MinY: 0.25, MaxX: 0.75, MaxY: 0.75}
		zoomCam.Projection.Jitter = scene3d.ProjectionJitterFromPixels(0.5, -0.25, 320, 240)
		pt := math3d.Vec3{X: 6.5, Y: 2.5, Z: -15}
		sPt, _, ok := zoomCam.WorldToScreen(pt, 320, 240)
		if !ok {
			t.Fatalf("revZ=%v WorldToScreen failed for point inside zoomed region", revZ)
		}
		ray := zoomCam.ScreenRay(sPt.X, sPt.Y, 320, 240)
		tHit := pt.Sub(ray.Origin).Dot(ray.Dir)
		if got := ray.At(tHit); !got.ApproxEqual(pt, 1e-2) {
			t.Fatalf("revZ=%v asymmetric ortho ScreenRay hit %v, want %v", revZ, got, pt)
		}
		fr := zoomCam.Frustum()
		if !fr.ContainsPoint(pt) || fr.ContainsPoint(math3d.Vec3{X: 0, Y: 0, Z: -15}) {
			t.Fatalf("revZ=%v asymmetric ortho Frustum containment mismatch", revZ)
		}
	}

	// SetAsymmetricOrthoBounds validation leaves projection unchanged on error.
	p := scene3d.OrthographicProjection(10, 1, 0.1, 100)
	if err := p.SetAsymmetricOrthoBounds(5, 5, -1, 1); err == nil {
		t.Fatal("expected error for left == right")
	}
	if err := p.SetAsymmetricOrthoBounds(-1, 1, 2, 1); err == nil {
		t.Fatal("expected error for bottom > top")
	}
	if err := p.SetAsymmetricOrthoBounds(float32(math.NaN()), 1, -1, 1); err == nil {
		t.Fatal("expected error for NaN bound")
	}
	if p.Asymmetric {
		t.Fatal("invalid SetAsymmetricOrthoBounds mutated projection")
	}
	if err := p.SetAsymmetricOrthoBounds(-2, 6, -3, 5); err != nil {
		t.Fatalf("valid SetAsymmetricOrthoBounds: %v", err)
	}
	if !p.Asymmetric || p.OrthoLeft != -2 || p.OrthoRight != 6 || p.OrthoBottom != -3 || p.OrthoTop != 5 {
		t.Fatalf("unexpected asymmetric ortho fields: %+v", p)
	}

	// Lerp between symmetric ortho and asymmetric ortho.
	sym := scene3d.OrthographicProjection(4, 1, 0.1, 100) // [-2, 2] x [-2, 2]
	asym := scene3d.AsymmetricOrthographicProjection(2, 6, 0, 4, 0.1, 100)
	mid := sym.Lerp(asym, 0.5)
	if !mid.Asymmetric || !math3d.ApproxEqual(mid.OrthoLeft, 0, eps) || !math3d.ApproxEqual(mid.OrthoRight, 4, eps) ||
		!math3d.ApproxEqual(mid.OrthoBottom, -1, eps) || !math3d.ApproxEqual(mid.OrthoTop, 3, eps) {
		t.Fatalf("ortho Lerp(sym, asym, 0.5) = %+v", mid)
	}
}
