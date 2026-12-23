package anim3d_test

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// buildHeroGraphDoc constructs a skinned glTF document with:
//   - Node 0: HeroMesh (not in Skin.Joints)
//   - Node 1: Hips -> children [Spine (2), LeftLeg (5)]
//   - Node 2: Spine -> children [Chest (3)]
//   - Node 3: Chest -> children [Head (4)]
//   - Node 4: Head
//   - Node 5: LeftLeg
//   - Animations: Idle, Walk, Run, Jump, Crouch, Slash, Recoil, WalkFwd, StrafeL, StrafeR
func buildHeroGraphDoc() *gltf.Document {
	idRot := math3d.QuatIdentity()
	one := math3d.Vec3One()
	nodes := []gltf.Node{
		{Name: "HeroMesh", Parent: -1, Mesh: 0, Skin: 0, Rotation: idRot, Scale: one},
		{Name: "Hips", Parent: -1, Children: []int{2, 5}, Rotation: idRot, Scale: one},
		{Name: "Spine", Parent: 1, Children: []int{3}, Rotation: idRot, Scale: one},
		{Name: "Chest", Parent: 2, Children: []int{4}, Rotation: idRot, Scale: one},
		{Name: "Head", Parent: 3, Rotation: idRot, Scale: one},
		{Name: "LeftLeg", Parent: 1, Rotation: idRot, Scale: one},
	}

	makeAnim := func(name string, dur float32, tracks map[int][2]math3d.Vec3) gltf.Animation {
		var channels []gltf.AnimationChannel
		for _, nodeIdx := range []int{1, 2, 3, 4, 5} {
			pair, ok := tracks[nodeIdx]
			if !ok {
				continue
			}
			channels = append(channels, gltf.AnimationChannel{
				TargetNode:    nodeIdx,
				Path:          gltf.PathTranslation,
				Interpolation: gltf.InterpolationLinear,
				Times:         []float32{0, dur},
				Values: []float32{
					pair[0].X, pair[0].Y, pair[0].Z,
					pair[1].X, pair[1].Y, pair[1].Z,
				},
				Stride: 3,
			})
		}
		return gltf.Animation{Name: name, Duration: dur, Channels: channels}
	}

	return &gltf.Document{
		Nodes: nodes,
		Skins: []gltf.Skin{
			{
				Name:     "HeroSkin",
				Skeleton: 1,
				Joints:   []int{1, 2, 3, 4, 5},
			},
		},
		Animations: []gltf.Animation{
			makeAnim("Idle", 1.0, map[int][2]math3d.Vec3{
				1: {{X: 0, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 0}},
				2: {{X: 0, Y: 0.5, Z: 0}, {X: 0, Y: 0.5, Z: 0}},
				3: {{X: 0, Y: 0.5, Z: 0}, {X: 0, Y: 0.5, Z: 0}},
				4: {{X: 0, Y: 0.3, Z: 0}, {X: 0, Y: 0.3, Z: 0}},
				5: {{X: 0, Y: -0.5, Z: 0}, {X: 0, Y: -0.5, Z: 0}},
			}),
			makeAnim("Walk", 1.0, map[int][2]math3d.Vec3{
				1: {{X: 0, Y: 1, Z: 0}, {X: 2, Y: 1, Z: 0}},
				2: {{X: 0, Y: 0.5, Z: 0}, {X: 0.4, Y: 0.5, Z: 0}},
				3: {{X: 0, Y: 0.5, Z: 0}, {X: 0.4, Y: 0.5, Z: 0}},
				4: {{X: 0, Y: 0.3, Z: 0}, {X: 0.2, Y: 0.3, Z: 0}},
				5: {{X: 0, Y: -0.5, Z: 0}, {X: 1.0, Y: -0.5, Z: 0}},
			}),
			makeAnim("Run", 0.5, map[int][2]math3d.Vec3{
				1: {{X: 0, Y: 1, Z: 0}, {X: 6, Y: 1, Z: 0}},
				2: {{X: 0, Y: 0.5, Z: 0}, {X: 1.2, Y: 0.5, Z: 0}},
				3: {{X: 0, Y: 0.5, Z: 0}, {X: 1.2, Y: 0.5, Z: 0}},
				4: {{X: 0, Y: 0.3, Z: 0}, {X: 0.6, Y: 0.3, Z: 0}},
				5: {{X: 0, Y: -0.5, Z: 0}, {X: 3.0, Y: -0.5, Z: 0}},
			}),
			makeAnim("Jump", 0.8, map[int][2]math3d.Vec3{
				1: {{X: 0, Y: 2, Z: 0}, {X: 0, Y: 3, Z: 0}},
				2: {{X: 0, Y: 0.6, Z: 0}, {X: 0, Y: 0.8, Z: 0}},
				3: {{X: 0, Y: 0.6, Z: 0}, {X: 0, Y: 0.8, Z: 0}},
				4: {{X: 0, Y: 0.4, Z: 0}, {X: 0, Y: 0.5, Z: 0}},
				5: {{X: 0, Y: -0.2, Z: 0}, {X: 0, Y: -0.1, Z: 0}},
			}),
			makeAnim("Crouch", 1.0, map[int][2]math3d.Vec3{
				1: {{X: 0, Y: 0.4, Z: 0}, {X: 0, Y: 0.4, Z: 0}},
				2: {{X: 0, Y: 0.3, Z: 0}, {X: 0, Y: 0.3, Z: 0}},
				3: {{X: 0, Y: 0.3, Z: 0}, {X: 0, Y: 0.3, Z: 0}},
				4: {{X: 0, Y: 0.2, Z: 0}, {X: 0, Y: 0.2, Z: 0}},
				5: {{X: 0, Y: -0.2, Z: 0}, {X: 0, Y: -0.2, Z: 0}},
			}),
			// Slash animates Spine/Chest/Head AND Hips/LeftLeg so we can prove the Spine mask isolates lower body!
			makeAnim("Slash", 0.5, map[int][2]math3d.Vec3{
				1: {{X: 99, Y: 99, Z: 0}, {X: 99, Y: 99, Z: 0}},
				2: {{X: 5, Y: 0.5, Z: 0}, {X: 5, Y: 0.5, Z: 0}},
				3: {{X: 10, Y: 0.5, Z: 0}, {X: 10, Y: 0.5, Z: 0}},
				4: {{X: 2, Y: 0.3, Z: 0}, {X: 2, Y: 0.3, Z: 0}},
				5: {{X: 88, Y: 88, Z: 0}, {X: 88, Y: 88, Z: 0}},
			}),
			// Recoil relative to Idle adds +2 on Spine and +4 on Chest.
			makeAnim("Recoil", 1.0, map[int][2]math3d.Vec3{
				2: {{X: 2, Y: 0.5, Z: 0}, {X: 2, Y: 0.5, Z: 0}},
				3: {{X: 4, Y: 0.5, Z: 0}, {X: 4, Y: 0.5, Z: 0}},
			}),
			makeAnim("WalkFwd", 1.0, map[int][2]math3d.Vec3{
				1: {{X: 0, Y: 1, Z: 10}, {X: 0, Y: 1, Z: 10}},
			}),
			makeAnim("StrafeL", 1.0, map[int][2]math3d.Vec3{
				1: {{X: -10, Y: 1, Z: 0}, {X: -10, Y: 1, Z: 0}},
			}),
			makeAnim("StrafeR", 1.0, map[int][2]math3d.Vec3{
				1: {{X: 10, Y: 1, Z: 0}, {X: 10, Y: 1, Z: 0}},
			}),
		},
	}
}

func assertPosesEqual(t *testing.T, label string, got, want anim3d.Pose, tol float32) {
	t.Helper()
	if len(got.Joints) != len(want.Joints) {
		t.Fatalf("%s: joint count = %d, want %d", label, len(got.Joints), len(want.Joints))
	}
	for i := range got.Joints {
		g, w := got.Joints[i], want.Joints[i]
		if !approxEqual(g.Pos.X, w.Pos.X, tol) || !approxEqual(g.Pos.Y, w.Pos.Y, tol) || !approxEqual(g.Pos.Z, w.Pos.Z, tol) {
			t.Fatalf("%s joint[%d] Pos = %v, want %v", label, i, g.Pos, w.Pos)
		}
		if !approxEqual(g.Scale.X, w.Scale.X, tol) || !approxEqual(g.Scale.Y, w.Scale.Y, tol) || !approxEqual(g.Scale.Z, w.Scale.Z, tol) {
			t.Fatalf("%s joint[%d] Scale = %v, want %v", label, i, g.Scale, w.Scale)
		}
		dot := g.Rot.Dot(w.Rot)
		if dot < 0 {
			dot = -dot
		}
		if !(1-dot <= tol) {
			t.Fatalf("%s joint[%d] Rot = %v, want %v (dot=%v)", label, i, g.Rot, w.Rot, dot)
		}
	}
}

func TestLoadGraphMatchesGoBuiltMachine(t *testing.T) {
	doc := buildHeroGraphDoc()
	const sampleYAML = `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: airborne
    type: bool
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: locomotion
        states:
          - name: locomotion
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Idle
                - at: 2
                  clip: Walk
                - at: 6
                  clip: Run
          - name: jump
            clip: Jump
        transitions:
          - from: locomotion
            to: jump
            when: airborne
            xfade: 0.12
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.2
      mask:
        branch: Spine
        weight: 1
      mode: override
`

	fsys := fstest.MapFS{
		"anims/hero.animgraph.yaml": {Data: []byte(sampleYAML)},
	}
	lib := resource.NewLibrary(fsys)
	graph, err := anim3d.LoadGraph(lib, "anims/hero.animgraph.yaml", doc)
	if err != nil {
		t.Fatalf("LoadGraph: %v", err)
	}

	// Build the equivalent Go machine + blend space + masked one-shot layer stack.
	clips, err := anim3d.ClipsFromGLTF(doc)
	if err != nil {
		t.Fatalf("ClipsFromGLTF: %v", err)
	}
	byName := map[string]*anim3d.Clip{}
	for _, c := range clips {
		cp := *c
		cp.Loop = true
		byName[c.Name] = &cp
	}
	slashClip := *byName["Slash"]
	slashClip.Loop = false

	loco := anim3d.NewBlendSpace1D(
		anim3d.BlendSample1D{Param: 0, Clip: byName["Idle"]},
		anim3d.BlendSample1D{Param: 2, Clip: byName["Walk"]},
		anim3d.BlendSample1D{Param: 6, Clip: byName["Run"]},
	)
	loco.ParamName = "speed"

	var airborne bool
	sm := anim3d.NewStateMachine("locomotion")
	sm.AddState(anim3d.State{Name: "locomotion", Blend1D: loco, ParamName: "speed"})
	sm.AddState(anim3d.State{Name: "jump", Clip: byName["Jump"]})
	sm.AddTransition(anim3d.Transition{
		From:          "locomotion",
		To:            "jump",
		BlendDuration: 120 * time.Millisecond,
		When:          func() bool { return airborne },
	})

	parents := []int{-1, -1, 1, 2, 3, 1}
	upperMask := anim3d.NewBoneMask(len(doc.Nodes), 0)
	upperMask.SetBranch(parents, 2, 1.0) // Spine = node 2

	slash := anim3d.NewOneShot(&slashClip, 100*time.Millisecond, 200*time.Millisecond)
	stack := anim3d.NewLayerStack(len(doc.Nodes))
	stack.AddLayer(anim3d.AnimLayer{Name: "base", Mode: anim3d.LayerOverride, Weight: 1, Sampler: sm})
	stack.AddLayer(anim3d.AnimLayer{Name: "upper", Mode: anim3d.LayerOverride, Weight: 1, Mask: upperMask, Sampler: slash})

	// Step 1: idle at speed=0
	graph.SetFloat("speed", 0)
	sm.SetParam("speed", 0)
	assertPosesEqual(t, "idle", graph.Update(100*time.Millisecond), stack.Update(100*time.Millisecond), 1e-5)

	// Step 2: blended walk/run at speed=4
	graph.SetFloat("speed", 4)
	sm.SetParam("speed", 4)
	for range 5 {
		assertPosesEqual(t, "loco speed=4", graph.Update(50*time.Millisecond), stack.Update(50*time.Millisecond), 1e-5)
	}

	// Step 3: fire upper-body one-shot attack; verify fade-in, hold, fade-out, auto-return, AND lower-body isolation.
	graph.Trigger("attack")
	slash.Fire()
	for step := range 12 {
		dt := 50 * time.Millisecond
		gp := graph.Update(dt)
		wp := stack.Update(dt)
		assertPosesEqual(t, "oneshot step", gp, wp, 1e-5)
		// Lower body joints (Hips=1, LeftLeg=5) must never pick up Slash's 99/88 values!
		if !(gp.Joints[1].Pos.X <= 10) || !(gp.Joints[5].Pos.X <= 10) {
			t.Fatalf("step %d: Spine mask leaked onto lower body: Hips=%v LeftLeg=%v", step, gp.Joints[1].Pos, gp.Joints[5].Pos)
		}
	}

	// Step 4: transition to jump with crossfade.
	graph.SetBool("airborne", true)
	airborne = true
	for range 5 {
		assertPosesEqual(t, "jump xfade", graph.Update(40*time.Millisecond), stack.Update(40*time.Millisecond), 1e-5)
	}
	if graph.CurrentState() != "jump" {
		t.Fatalf("CurrentState = %q, want jump", graph.CurrentState())
	}
}

func TestLoadGraphRefusesUnknownNamesWithFileAndLine(t *testing.T) {
	doc := buildHeroGraphDoc()
	cases := []struct {
		name      string
		yaml      string
		wantField string
		wantLine  int
		wantSub   string
	}{
		{
			name: "UnknownStateClip",
			yaml: `type: animgraph
version: 1
model: models/hero.glb
root:
  layers:
    - name: base
      machine:
        entry: idle
        states:
          - name: idle
            clip: NoSuchClip
`,
			wantField: "root.layers[0].machine.states[0].clip",
			wantLine:  11,
			wantSub:   "NoSuchClip",
		},
		{
			name: "UnknownBlend1DClip",
			yaml: `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: speed
    type: float
root:
  layers:
    - name: base
      machine:
        entry: loco
        states:
          - name: loco
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Idle
                - at: 2
                  clip: MissingWalk
`,
			wantField: "root.layers[0].machine.states[0].blend1d.samples[1].clip",
			wantLine:  20,
			wantSub:   "MissingWalk",
		},
		{
			name: "UnknownBoneBranch",
			yaml: `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: attack
    type: trigger
root:
  layers:
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
      mask:
        branch: UnknownBone
        weight: 1
`,
			wantField: "root.layers[0].mask.branch",
			wantLine:  14,
			wantSub:   "UnknownBone",
		},
		{
			name: "NonSkinMeshNodeRefusedAsBone",
			yaml: `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: attack
    type: trigger
root:
  layers:
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
      mask:
        branch: HeroMesh
        weight: 1
`,
			wantField: "root.layers[0].mask.branch",
			wantLine:  14,
			wantSub:   "HeroMesh",
		},
		{
			name: "UnknownBoneInBonesList",
			yaml: `type: animgraph
version: 1
model: models/hero.glb
root:
  layers:
    - name: base
      clip: Idle
      mask:
        bones:
          - bone: Spine
            weight: 1
          - bone: MissingWing
            weight: 0.5
`,
			wantField: "root.layers[0].mask.bones[1].bone",
			wantLine:  12,
			wantSub:   "MissingWing",
		},
		{
			name: "UnknownConditionParam",
			yaml: `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: speed
    type: float
root:
  layers:
    - name: base
      machine:
        entry: idle
        states:
          - name: idle
            clip: Idle
          - name: jump
            clip: Jump
        transitions:
          - from: idle
            to: jump
            when: airborne
`,
			wantField: "root.layers[0].machine.transitions[0].when",
			wantLine:  20,
			wantSub:   "airborne",
		},
		{
			name: "UnknownAddRefClip",
			yaml: `type: animgraph
version: 1
model: models/hero.glb
root:
  layers:
    - name: base
      clip: Idle
    - name: recoil
      add:
        clip: Recoil
        ref: MissingRef
`,
			wantField: "root.layers[1].add.ref",
			wantLine:  11,
			wantSub:   "MissingRef",
		},
		{
			name: "UnknownBlendParam",
			yaml: `type: animgraph
version: 1
model: models/hero.glb
root:
  layers:
    - name: base
      blend1d:
        param: ghostParam
        samples:
          - at: 0
            clip: Idle
`,
			wantField: "root.layers[0].blend1d.param",
			wantLine:  8,
			wantSub:   "ghostParam",
		},
	}

	const filePath = "anims/hero.animgraph.yaml"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{filePath: {Data: []byte(tc.yaml)}}
			lib := resource.NewLibrary(fsys)
			_, err := anim3d.LoadGraph(lib, filePath, doc)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("err = %T (%v), want *loaderr.Error", err, err)
			}
			if le.File != filePath {
				t.Errorf("File = %q, want %q", le.File, filePath)
			}
			if le.Line != tc.wantLine {
				t.Errorf("Line = %d, want %d (err: %v)", le.Line, tc.wantLine, le)
			}
			if le.Field != tc.wantField {
				t.Errorf("Field = %q, want %q", le.Field, tc.wantField)
			}
			if !strings.Contains(le.Error(), tc.wantSub) {
				t.Errorf("Error() = %q, want substring %q", le.Error(), tc.wantSub)
			}
		})
	}
}

func TestGraphFeaturesTimeScaleSeekAddBlend2DTravelAndPaths(t *testing.T) {
	doc := buildHeroGraphDoc()
	const graphYAML = `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: strafeX
    type: float
  - name: strafeY
    type: float
  - name: rate
    type: float
  - name: recoilAmt
    type: float
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: locomotion
        states:
          - name: locomotion
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Idle
                - at: 2
                  clip: Walk
          - name: strafe
            blend2d:
              paramX: strafeX
              paramY: strafeY
              samples:
                - x: 0
                  y: 1
                  clip: WalkFwd
                - x: -1
                  y: 0
                  clip: StrafeL
                - x: 1
                  y: 0
                  clip: StrafeR
          - name: jump
            clip: Jump
          - name: crouch
            clip: Crouch
        transitions:
          - from: locomotion
            to: jump
            xfade: 0.1
          - from: jump
            to: crouch
            xfade: 0.1
          - from: locomotion
            to: strafe
            xfade: 0.05
      timeScale:
        param: rate
    - name: recoil
      add:
        clip: Recoil
        ref: Idle
        param: recoilAmt
      mask:
        branch: Spine
        weight: 1
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.1
      mask:
        branch: Spine
        weight: 1
      mode: override
`

	g, err := anim3d.ParseGraph([]byte(graphYAML), doc)
	if err != nil {
		t.Fatalf("ParseGraph: %v", err)
	}

	// Parameter path addressing: set locomotion blend_position to 2 (Walk) and time_scale to 0 (paused).
	g.SetFloat("parameters/locomotion/blend_position", 2)
	if got := g.Float("speed"); got != 2 {
		t.Fatalf("Float(speed) = %v, want 2", got)
	}
	g.SetFloat("rate", 0)
	pPaused := g.Update(500 * time.Millisecond)
	if !approxEqual(pPaused.Joints[1].Pos.X, 0, 1e-4) {
		t.Fatalf("paused Walk Hips.X = %v, want 0", pPaused.Joints[1].Pos.X)
	}

	// Double playback rate: 250ms wall time advances Walk (1s clip, X: 0->2) by 500ms -> X = 1.0.
	g.SetFloat("rate", 2)
	pFast := g.Update(250 * time.Millisecond)
	if !approxEqual(pFast.Joints[1].Pos.X, 1.0, 1e-4) {
		t.Fatalf("2x rate Walk Hips.X = %v, want 1.0", pFast.Joints[1].Pos.X)
	}

	// Additive by name (Recoil relative to Idle): Spine delta = +2, Chest delta = +4; at amount 0.5 -> +1 / +2.
	g.SetFloat("rate", 1)
	g.SetFloat("speed", 0) // back to Idle (Spine.X = 0, Chest.X = 0)
	g.SetFloat("recoilAmt", 0.5)
	pAdd := g.Update(10 * time.Millisecond)
	if !approxEqual(pAdd.Joints[2].Pos.X, 1.0, 1e-4) || !approxEqual(pAdd.Joints[3].Pos.X, 2.0, 1e-4) {
		t.Fatalf("additive recoil Spine.X=%v Chest.X=%v, want 1.0 / 2.0", pAdd.Joints[2].Pos.X, pAdd.Joints[3].Pos.X)
	}
	// Reset recoil.
	g.SetFloat("recoilAmt", 0)

	// One-shot fired via path ("parameters/upper/fire") fades in, peaks, fades out, and auto-returns.
	g.Trigger("parameters/upper/fire")
	pIn := g.Update(50 * time.Millisecond) // fadeIn halfway: lerp(0, 5, 0.5) = 2.5 on Spine
	if !approxEqual(pIn.Joints[2].Pos.X, 2.5, 1e-4) {
		t.Fatalf("oneShot fadeIn Spine.X = %v, want 2.5", pIn.Joints[2].Pos.X)
	}
	pHold := g.Update(200 * time.Millisecond) // t=250ms (hold): Spine.X = 5
	if !approxEqual(pHold.Joints[2].Pos.X, 5.0, 1e-4) {
		t.Fatalf("oneShot hold Spine.X = %v, want 5.0", pHold.Joints[2].Pos.X)
	}
	pOut := g.Update(200 * time.Millisecond) // t=450ms (fadeOut halfway): Spine.X = 2.5
	if !approxEqual(pOut.Joints[2].Pos.X, 2.5, 1e-4) {
		t.Fatalf("oneShot fadeOut Spine.X = %v, want 2.5", pOut.Joints[2].Pos.X)
	}
	pDone := g.Update(50 * time.Millisecond) // t=500ms: auto-returned to Idle (Spine.X = 0)
	if !approxEqual(pDone.Joints[2].Pos.X, 0, 1e-4) {
		t.Fatalf("oneShot auto-return Spine.X = %v, want 0", pDone.Joints[2].Pos.X)
	}

	// Multi-hop Travel: locomotion -> jump (100ms) -> crouch (100ms).
	if !g.Travel("crouch") {
		t.Fatal("Travel(crouch) = false, want true")
	}
	if g.CurrentState() != "jump" {
		t.Fatalf("Travel hop 1 state = %q, want jump", g.CurrentState())
	}
	g.Update(100 * time.Millisecond)
	if g.CurrentState() != "crouch" {
		t.Fatalf("Travel hop 2 state = %q, want crouch", g.CurrentState())
	}
	pCrouch := g.Update(100 * time.Millisecond)
	if !approxEqual(pCrouch.Joints[1].Pos.Y, 0.4, 1e-4) {
		t.Fatalf("crouch Hips.Y = %v, want 0.4", pCrouch.Joints[1].Pos.Y)
	}

	// Blend2D via path parameters/strafe/blend_position.{x,y}.
	g.Machine("base").SetState("strafe", 0)
	g.SetFloat("parameters/strafe/blend_position.x", -1)
	g.SetFloat("parameters/strafe/blend_position.y", 0)
	pLeft := g.Update(50 * time.Millisecond)
	if !approxEqual(pLeft.Joints[1].Pos.X, -10, 1e-4) {
		t.Fatalf("blend2d StrafeL Hips.X = %v, want -10", pLeft.Joints[1].Pos.X)
	}
	g.SetFloat("parameters/strafe/blend_position.x", 1)
	pRight := g.Update(50 * time.Millisecond)
	if !approxEqual(pRight.Joints[1].Pos.X, 10, 1e-4) {
		t.Fatalf("blend2d StrafeR Hips.X = %v, want 10", pRight.Joints[1].Pos.X)
	}
}

func TestGraphTimeSeekAndBlendLayer(t *testing.T) {
	doc := buildHeroGraphDoc()
	const y = `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: scrub
    type: float
  - name: mix
    type: float
root:
  layers:
    - name: scrubLayer
      clip: Walk
      timeSeek:
        param: scrub
      timeScale:
        scale: 0
    - name: blendLayer
      blend:
        a: Idle
        b: Crouch
        param: mix
      weight: 0
`
	g, err := anim3d.ParseGraph([]byte(y), doc)
	if err != nil {
		t.Fatalf("ParseGraph: %v", err)
	}
	g.SetFloat("scrub", 0.5)
	p := g.Update(100 * time.Millisecond)
	// Walk translates Hips.X from 0 to 2 over 1s; at t=0.5s with timeScale=0, Hips.X = 1.0.
	if !approxEqual(p.Joints[1].Pos.X, 1.0, 1e-4) {
		t.Fatalf("scrubbed Hips.X = %v, want 1.0", p.Joints[1].Pos.X)
	}

	// Enable blendLayer via weight path and blend halfway between Idle (Y=1.0) and Crouch (Y=0.4) -> Y=0.7.
	g.SetFloat("parameters/blendLayer/weight", 1)
	g.SetFloat("mix", 0.5)
	p2 := g.Update(16 * time.Millisecond)
	if !approxEqual(p2.Joints[1].Pos.Y, 0.7, 1e-4) {
		t.Fatalf("blendLayer Hips.Y = %v, want 0.7", p2.Joints[1].Pos.Y)
	}
}

func TestGraphRoundTripDeterminism(t *testing.T) {
	doc := buildHeroGraphDoc()
	const raw = `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: animgraph
version: 1
name: Hero
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: airborne
    type: bool
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: locomotion
        states:
          - name: locomotion
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Idle
                - at: 2
                  clip: Walk
                - at: 6
                  clip: Run
          - name: jump
            clip: Jump
        transitions:
          - from: locomotion
            to: jump
            when: airborne
            xfade: 0.12
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.2
      mask:
        branch: Spine
        weight: 1
      mode: override
`
	ag, err := resource.ParseAs[*resource.AnimGraph]([]byte(raw))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	enc1, err := resource.Encode(ag)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	ag2, err := resource.ParseAs[*resource.AnimGraph](enc1)
	if err != nil {
		t.Fatalf("ParseAs 2: %v", err)
	}
	enc2, err := resource.Encode(ag2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("Encode not deterministic:\n%s\nvs\n%s", enc1, enc2)
	}
	if !bytes.Equal(enc1, []byte(raw)) {
		t.Fatalf("round-trip changed canonical YAML:\n--- want\n%s\n--- got\n%s", raw, enc1)
	}

	g1, err := anim3d.ParseGraph([]byte(raw), doc)
	if err != nil {
		t.Fatalf("ParseGraph 1: %v", err)
	}
	g2, err := anim3d.ParseGraph(enc2, doc)
	if err != nil {
		t.Fatalf("ParseGraph 2: %v", err)
	}
	g1.SetFloat("speed", 3)
	g2.SetFloat("speed", 3)
	g1.Trigger("attack")
	g2.Trigger("attack")
	for range 6 {
		assertPosesEqual(t, "roundtrip pose", g1.Update(50*time.Millisecond), g2.Update(50*time.Millisecond), 0)
	}
}

func TestGraphUnskinnedBoneMaskAndEdgeCases(t *testing.T) {
	// 1. Unskinned glTF doc resolves bone masks via doc.Nodes hierarchy.
	unskinned := buildHeroGraphDoc()
	unskinned.Skins = nil
	const unskinnedYAML = `type: animgraph
version: 1
model: models/prop.glb
params:
  - name: attack
    type: trigger
  - name: upperWeight
    type: float
root:
  layers:
    - name: base
      clip: Idle
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0
        fadeOut: 0
      mask:
        branch: Spine
        weight: 1
        bones:
          - bone: Head
            weight: 0
      weightParam: upperWeight
`
	g, err := anim3d.ParseGraph([]byte(unskinnedYAML), unskinned)
	if err != nil {
		t.Fatalf("ParseGraph unskinned: %v", err)
	}
	g.SetFloat("upperWeight", 0.5)
	// Float path reflects weightParam immediately before Update.
	if got := g.Float("parameters/upper/weight"); !approxEqual(got, 0.5, 1e-4) {
		t.Fatalf("Float(parameters/upper/weight) = %v, want 0.5", got)
	}
	g.Trigger("attack")
	p := g.Update(50 * time.Millisecond)
	// Spine (node 2) blended halfway from Idle(0) to Slash(5) -> 2.5.
	// Head (node 4) explicitly overridden to weight 0 -> stays Idle(0).
	// Hips (node 1) outside Spine branch -> stays Idle(0).
	if !approxEqual(p.Joints[2].Pos.X, 2.5, 1e-4) || !approxEqual(p.Joints[4].Pos.X, 0, 1e-4) || !approxEqual(p.Joints[1].Pos.X, 0, 1e-4) {
		t.Fatalf("unskinned mask pose: Hips.X=%v Spine.X=%v Head.X=%v, want 0 / 2.5 / 0", p.Joints[1].Pos.X, p.Joints[2].Pos.X, p.Joints[4].Pos.X)
	}

	// 2. TimeSeek with BOTH initial time and param preserves initial time AND re-seeks on repeated SetFloat with same value.
	doc := buildHeroGraphDoc()
	const seekYAML = `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: scrub
    type: float
root:
  layers:
    - name: walk
      clip: Walk
      timeSeek:
        time: 0.5
        param: scrub
`
	gs, err := anim3d.ParseGraph([]byte(seekYAML), doc)
	if err != nil {
		t.Fatalf("ParseGraph timeSeek: %v", err)
	}
	// Initial time: 0.5s must NOT be overwritten by default param value 0.
	if p0 := gs.Pose(); !approxEqual(p0.Joints[1].Pos.X, 1.0, 1e-4) {
		t.Fatalf("initial timeSeek Pose Hips.X = %v, want 1.0", p0.Joints[1].Pos.X)
	}
	// Advance by 200ms -> t = 0.7s -> Walk Hips.X = 1.4.
	if p1 := gs.Update(200 * time.Millisecond); !approxEqual(p1.Joints[1].Pos.X, 1.4, 1e-4) {
		t.Fatalf("after +200ms Hips.X = %v, want 1.4", p1.Joints[1].Pos.X)
	}
	// Explicitly SetFloat("scrub", 0.5), advance, then SetFloat("scrub", 0.5) AGAIN to re-seek back to 0.5s.
	gs.SetFloat("scrub", 0.5)
	if got := gs.Float("parameters/walk/time_seek"); !approxEqual(got, 0.5, 1e-4) {
		t.Fatalf("pending time_seek Float = %v, want 0.5", got)
	}
	if p2 := gs.Pose(); !approxEqual(p2.Joints[1].Pos.X, 1.0, 1e-4) {
		t.Fatalf("after first scrub=0.5 Hips.X = %v, want 1.0", p2.Joints[1].Pos.X)
	}
	gs.Update(250 * time.Millisecond) // t = 0.75s -> X = 1.5
	gs.SetFloat("scrub", 0.5)         // same value again must still re-seek back to 0.5s!
	if p3 := gs.Pose(); !approxEqual(p3.Joints[1].Pos.X, 1.0, 1e-4) {
		t.Fatalf("after repeated scrub=0.5 Hips.X = %v, want 1.0", p3.Joints[1].Pos.X)
	}

	// 3. Two machine layers with identical state name "idle" both sync their own timeScale bindings, and wildcard "*" transition works.
	const twoMachinesYAML = `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: rateA
    type: float
  - name: rateB
    type: float
  - name: goJump
    type: bool
root:
  layers:
    - name: lower
      machine:
        entry: idle
        states:
          - name: idle
            clip: Walk
            timeScale:
              param: rateA
          - name: jump
            clip: Jump
        transitions:
          - from: '*'
            to: jump
            when: goJump
            xfade: 0
    - name: upper
      machine:
        entry: idle
        states:
          - name: idle
            clip: Walk
            timeScale:
              param: rateB
      mask:
        branch: Spine
        weight: 1
`
	gm, err := anim3d.ParseGraph([]byte(twoMachinesYAML), doc)
	if err != nil {
		t.Fatalf("ParseGraph twoMachines: %v", err)
	}
	gm.SetFloat("rateA", 0)
	gm.SetFloat("rateB", 2)
	// Walk animates Hips.X 0->2 and Spine.X 0->0.4 over 1s.
	// With rateA=0 and rateB=2 over 250ms: Hips stays at 0 (lower paused), Spine advances 500ms -> 0.2!
	pm := gm.Update(250 * time.Millisecond)
	if !approxEqual(pm.Joints[1].Pos.X, 0, 1e-4) || !approxEqual(pm.Joints[2].Pos.X, 0.2, 1e-4) {
		t.Fatalf("duplicate state name timeScales: Hips.X=%v Spine.X=%v, want 0 / 0.2", pm.Joints[1].Pos.X, pm.Joints[2].Pos.X)
	}
	// Wildcard "*" transition fires when goJump becomes true.
	gm.SetBool("goJump", true)
	gm.Update(16 * time.Millisecond)
	if gm.LayerState("lower") != "jump" {
		t.Fatalf("wildcard transition state = %q, want jump", gm.LayerState("lower"))
	}
}

func TestGraphYAMLModifiersAndValidation(t *testing.T) {
	doc := buildHumanoidTestDoc()
	// Add an Idle animation targeting Hips so the graph can play a real clip.
	doc.Animations = []gltf.Animation{
		{
			Name:     "Idle",
			Duration: 1.0,
			Channels: []gltf.AnimationChannel{
				{
					TargetNode:    1,
					Path:          gltf.PathTranslation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0, 1},
					Values:        []float32{0, 1, 0, 0, 1, 0},
					Stride:        3,
				},
			},
		},
	}

	const yamlGraph = `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: lookWeight
    type: float
root:
  layers:
    - name: base
      clip: Idle
modifiers:
  - name: headLook
    influenceParam: lookWeight
    lookAt:
      bone: Head
      forward: [0, 0, -1]
      maxYaw: 1.2
      maxPitch: 0.6
  - name: leftLeg
    twoBoneIK:
      root: UpperLeg.L
      mid: LowerLeg.L
      tip: Foot.L
      poleBone: Knee.L
  - name: rightArm
    chainIK:
      root: Spine
      tip: Hand.R
      solver: ccd
      iterations: 15
      limits:
        - bone: Forearm.R
          minAngle: 0
          maxAngle: 1.0
  - name: feet
    footPlacement:
      pelvis: Hips
      foot: Foot.R
      poleBone: Knee.R
`

	g, err := anim3d.ParseGraph([]byte(yamlGraph), doc)
	if err != nil {
		t.Fatalf("ParseGraph with modifiers: %v", err)
	}
	if g.Modifiers() == nil || g.Rig() == nil {
		t.Fatal("expected non-nil Modifiers and Rig on Graph")
	}

	// Drive lookWeight = 0 -> LookAt disabled; lookWeight = 1 -> Head aims at target.
	g.SetFloat("lookWeight", 0)
	basePose := g.Rig().RestPose()
	g.SetModifierTarget("Head", math3d.Vec3{X: 1, Y: 1.75, Z: -1})
	g.SetFootPlacementRay(func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
		return math3d.Vec3{X: from.X, Y: 0.1, Z: from.Z}, math3d.Vec3Up(), true
	})

	headIdx, _ := g.Rig().BoneIndex("Head")
	pOff := g.ApplyModifiers(basePose, math3d.Mat4Identity(), time.Second/60).Clone()
	if !pOff.Joints[headIdx].Rot.ApproxEqual(basePose.Joints[headIdx].Rot, 1e-4) {
		t.Fatalf("Head rotated when lookWeight=0: %+v", pOff.Joints[headIdx].Rot)
	}

	g.SetFloat("lookWeight", 1)
	pOn := g.ApplyModifiers(basePose, math3d.Mat4Identity(), time.Second/60).Clone()
	if pOn.Joints[headIdx].Rot.ApproxEqual(basePose.Joints[headIdx].Rot, 1e-2) {
		t.Fatal("Head did not rotate when lookWeight=1")
	}

	// Bone-name and hierarchy validation returns located *loaderr.Error.
	for _, tc := range []struct {
		name, replaceFrom, replaceTo, wantField string
	}{
		{"UnknownLookAtBone", "bone: Head", "bone: GhostHead", "modifiers[0].lookAt.bone"},
		{"NonSkinMeshNode", "bone: Head", "bone: MeshNode", "modifiers[0].lookAt.bone"},
		{"InvertedTwoBoneIK", "root: UpperLeg.L\n      mid: LowerLeg.L\n      tip: Foot.L", "root: Foot.L\n      mid: LowerLeg.L\n      tip: UpperLeg.L", "modifiers[1].twoBoneIK.mid"},
		{"LimitNotInChain", "bone: Forearm.R", "bone: Head", "modifiers[2].chainIK.limits[0].bone"},
		{"UnknownFootBone", "foot: Foot.R", "foot: GhostFoot", "modifiers[3].footPlacement.foot"},
		{"InvertedFootLowerLeg", "foot: Foot.R", "foot: Foot.R\n      lowerLeg: Head", "modifiers[3].footPlacement.lowerLeg"},
		{"InvertedFootUpperLeg", "foot: Foot.R", "foot: Foot.R\n      upperLeg: Foot.R", "modifiers[3].footPlacement.upperLeg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := strings.Replace(yamlGraph, tc.replaceFrom, tc.replaceTo, 1)
			_, err := anim3d.ParseGraph([]byte(bad), doc)
			e, ok := loaderr.As(err)
			if !ok || e.Field != tc.wantField || e.Line <= 0 {
				t.Fatalf("ParseGraph(%s) err = %v, want *loaderr.Error at %s with line > 0", tc.name, err, tc.wantField)
			}
		})
	}
}

func TestGraphJointCurvesMatchPlayer(t *testing.T) {
	doc := buildHeroGraphDoc()
	keys := []float32{0, 1}
	channels := []gltf.AnimationChannel{
		{TargetNode: 1, Path: gltf.PathTranslation, Times: []float32{0, .5, 1}, Values: []float32{0, 0, 0, 2, 0, 0, 4, 0, 0}, Stride: 3, Interpolation: gltf.InterpolationStep},
		{TargetNode: 1, Path: gltf.PathScale, Times: keys, Values: []float32{0, 0, 0, 1, 1, 1, 4, 0, 0, 0, 0, 0, 1, 1, 1, 0, 0, 0}, Stride: 3, Interpolation: gltf.InterpolationCubicSpline},
		{TargetNode: 1, Path: gltf.PathRotation, Times: keys, Values: []float32{0, 0, 0, 0, 0, 0, 0, 1, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0}, Stride: 4, Interpolation: gltf.InterpolationCubicSpline},
	}
	doc.Animations = []gltf.Animation{{Name: "Hold", Duration: 1, Channels: channels}}
	g, err := anim3d.ParseGraph([]byte(`type: animgraph
version: 1
model: hero.glb
root:
  layers:
    - name: body
      machine:
        entry: hold
        states:
          - {name: hold, clip: Hold, loop: false}
`), doc)
	if err != nil {
		t.Fatal(err)
	}
	p, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.PlayByName("Hold"); err != nil {
		t.Fatal(err)
	}
	p.SetLoop(false)
	var last time.Duration
	for _, ms := range []time.Duration{0, 250, 499, 500, 750, 1000} {
		at := ms * time.Millisecond
		p.Seek(at)
		want := p.LocalTransform(1)
		channels[0].Values[0] = 99
		keys[1] = 2
		got := g.Update(at - last).Joints[1]
		channels[0].Values[0] = 0
		keys[1] = 1
		if !got.Pos.ApproxEqual(want.Pos, 1e-5) || !got.Rot.ApproxEqual(want.Rot, 1e-5) || !got.Scale.ApproxEqual(want.Scale, 1e-5) {
			t.Errorf("at %v graph %+v, player %+v", at, got, want)
		}
		last = at
	}
}
