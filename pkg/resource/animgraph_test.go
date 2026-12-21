package resource_test

import (
	"bytes"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestAnimGraphRoundTrip(t *testing.T) {
	const full = `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: animgraph
version: 1
name: HeroFull
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: strafe
    type: float
  - name: forward
    type: float
  - name: rate
    type: float
  - name: scrub
    type: float
  - name: recoilAmt
    type: float
  - name: mixWeight
    type: float
  - name: upperWeight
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
                  footPhaseOffset: 0.25
                - at: 6
                  clip: Run
            timeScale:
              scale: 1
              param: rate
          - name: strafe2d
            blend2d:
              paramX: strafe
              paramY: forward
              samples:
                - x: 0
                  "y": 1
                  clip: WalkFwd
                - x: -1
                  "y": 0
                  clip: StrafeL
                  footPhaseOffset: 0.5
          - name: jump
            clip: Jump
            loop: false
            speed: 1.25
          - name: poseScrub
            clip: Idle
            timeSeek:
              param: scrub
        transitions:
          - from: locomotion
            to: jump
            when: airborne
            xfade: 0.12
          - from: '*'
            to: locomotion
            when: '!airborne'
            xfade: 0.15
          - from: jump
            to: locomotion
            exitTime: 0.9
            xfade: 0.1
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.2
      mask:
        branch: Spine
        weight: 1
        bones:
          - bone: Head
            weight: 0.5
      mode: override
      weight: 0.9
      weightParam: upperWeight
    - name: recoil
      add:
        clip: Recoil
        ref: Idle
        param: recoilAmt
        amount: 0.8
        loop: false
      mask:
        branch: Spine
        weight: 1
      mode: additive
    - name: lean
      blend:
        a: Idle
        b: Walk
        param: mixWeight
        weight: 0.5
        loop: true
      timeScale:
        scale: 0.5
      timeSeek:
        time: 0.25
`
	g, err := resource.ParseAs[*resource.AnimGraph]([]byte(full))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	if g.Root.Layers[0].Machine.States[0].Blend1D == nil {
		t.Fatal("blend1d not decoded")
	}
	if g.Root.Layers[0].Machine.States[1].Blend2D == nil {
		t.Fatal("blend2d not decoded")
	}
	out1, err := resource.Encode(g)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	g2, err := resource.ParseAs[*resource.AnimGraph](out1)
	if err != nil {
		t.Fatalf("ParseAs 2: %v", err)
	}
	out2, err := resource.Encode(g2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(out1, out2) {
		t.Fatalf("round-trip not deterministic:\n--- out1\n%s\n--- out2\n%s", out1, out2)
	}
	if !bytes.Equal(out1, []byte(full)) {
		t.Fatalf("encoded output differs from canonical YAML:\n--- want\n%s\n--- got\n%s", full, out1)
	}
}

func TestAnimGraphRefusesInconsistentGraphs(t *testing.T) {
	const head = "type: animgraph\nversion: 1\nmodel: models/hero.glb\nparams: [{name: speed, type: float}, {name: attack, type: trigger}]\nroot:\n  layers:\n"
	const base = "    - name: base\n      machine:\n        entry: idle\n        states:\n          - {name: idle, clip: Idle}\n"
	for _, tc := range []struct{ name, body, field string }{
		{"NoLayers", "type: animgraph\nversion: 1\nmodel: models/hero.glb\nroot: {layers: []}\n", "root.layers"},
		{"BadParamType", "type: animgraph\nversion: 1\nmodel: models/hero.glb\nparams: [{name: speed, type: vector}]\nroot:\n  layers:\n" + base, "params[0].type"},
		{"DuplicateLayer", head + base + base, "root.layers[1].name"},
		{"LayerWithoutContent", head + "    - name: base\n", "root.layers[0]"},
		{"LayerTwoSources", head + "    - name: base\n      clip: Idle\n      oneShot: {clip: Slash, fire: attack}\n", "root.layers[0]"},
		{"UnknownEntry", head + "    - name: base\n      machine:\n        entry: run\n        states:\n          - {name: idle, clip: Idle}\n", "root.layers[0].machine.entry"},
		{"StateWithoutClip", head + "    - name: base\n      machine:\n        entry: idle\n        states:\n          - {name: idle}\n", "root.layers[0].machine.states[0]"},
		{"StateTwoSources", head + "    - name: base\n      machine:\n        entry: idle\n        states:\n          - {name: idle, clip: Idle, blend1d: {param: speed, samples: [{at: 0, clip: Idle}]}}\n", "root.layers[0].machine.states[0]"},
		{"TransitionToUnknownState", head + base + "        transitions:\n          - {from: idle, to: jump}\n", "root.layers[0].machine.transitions[0].to"},
		{"TransitionNegativeExitTime", head + base + "        transitions:\n          - {from: idle, to: idle, exitTime: -0.5}\n", "root.layers[0].machine.transitions[0].exitTime"},
		{"TransitionInfiniteExitTime", head + base + "        transitions:\n          - {from: idle, to: idle, exitTime: .inf}\n", "root.layers[0].machine.transitions[0].exitTime"},
		{"BlendByTrigger", head + "    - name: base\n      machine:\n        entry: move\n        states:\n          - {name: move, blend1d: {param: attack, samples: [{at: 0, clip: Idle}]}}\n", "root.layers[0].machine.states[0].blend1d.param"},
		{"SamplesOutOfOrder", head + "    - name: base\n      machine:\n        entry: move\n        states:\n          - {name: move, blend1d: {param: speed, samples: [{at: 2, clip: Walk}, {at: 0, clip: Idle}]}}\n", "root.layers[0].machine.states[0].blend1d.samples[1].at"},
		{"Blend2DBadParamX", head + "    - name: base\n      blend2d: {paramX: attack, paramY: speed, samples: [{x: 0, y: 0, clip: Idle}]}\n", "root.layers[0].blend2d.paramX"},
		{"Blend2DBadParamY", head + "    - name: base\n      blend2d: {paramX: speed, paramY: missing, samples: [{x: 0, y: 0, clip: Idle}]}\n", "root.layers[0].blend2d.paramY"},
		{"Blend2DNoSamples", head + "    - name: base\n      blend2d: {paramX: speed, paramY: speed, samples: []}\n", "root.layers[0].blend2d.samples"},
		{"BlendMissingA", head + "    - name: base\n      blend: {b: Walk}\n", "root.layers[0].blend.a"},
		{"BlendWeightOutOfRange", head + "    - name: base\n      blend: {a: Idle, b: Walk, weight: 1.5}\n", "root.layers[0].blend.weight"},
		{"AddMissingClip", head + "    - name: base\n      add: {amount: 0.5}\n", "root.layers[0].add.clip"},
		{"AddBadParam", head + "    - name: base\n      add: {clip: Recoil, param: attack}\n", "root.layers[0].add.param"},
		{"AddAmountOutOfRange", head + "    - name: base\n      add: {clip: Recoil, amount: -0.1}\n", "root.layers[0].add.amount"},
		{"TimeScaleEmpty", head + base + "      timeScale: {}\n", "root.layers[0].timeScale"},
		{"TimeScaleNegative", head + base + "      timeScale: {scale: -1}\n", "root.layers[0].timeScale.scale"},
		{"TimeScaleBadParam", head + base + "      timeScale: {param: attack}\n", "root.layers[0].timeScale.param"},
		{"TimeSeekEmpty", head + base + "      timeSeek: {}\n", "root.layers[0].timeSeek"},
		{"TimeSeekNegative", head + base + "      timeSeek: {time: -0.5}\n", "root.layers[0].timeSeek.time"},
		{"TimeSeekBadParam", head + base + "      timeSeek: {param: attack}\n", "root.layers[0].timeSeek.param"},
		{"FireByFloat", head + "    - name: upper\n      oneShot: {clip: Slash, fire: speed}\n", "root.layers[0].oneShot.fire"},
		{"MaskWeight", head + base + "      mask: {branch: Spine, weight: 2}\n", "root.layers[0].mask.weight"},
		{"MaskBoneEmpty", head + base + "      mask: {bones: [{bone: '', weight: 1}]}\n", "root.layers[0].mask.bones[0].bone"},
		{"MaskBoneWeight", head + base + "      mask: {bones: [{bone: Spine, weight: 1.5}]}\n", "root.layers[0].mask.bones[0].weight"},
		{"LayerWeight", head + base + "      weight: 2\n", "root.layers[0].weight"},
		{"LayerWeightParam", head + base + "      weightParam: attack\n", "root.layers[0].weightParam"},
		{"BadMode", head + base + "      mode: multiply\n", "root.layers[0].mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte(tc.body))
			e, ok := loaderr.As(err)
			if !ok || e.Field != tc.field {
				t.Fatalf("Parse err = %v, want a *loaderr.Error at %s", err, tc.field)
			}
		})
	}
}

func TestLibraryAnimGraphAndSource(t *testing.T) {
	raw := []byte("type: animgraph\nversion: 1\nmodel: models/hero.glb\nroot:\n  layers:\n    - name: base\n      clip: Idle\n")
	fsys := fstest.MapFS{
		"anims/hero.animgraph.yaml": {Data: raw},
	}
	lib := resource.NewLibrary(fsys)
	ag, err := lib.AnimGraph("anims/hero.animgraph.yaml")
	if err != nil {
		t.Fatalf("AnimGraph: %v", err)
	}
	if ag.Model != "models/hero.glb" {
		t.Fatalf("Model = %q, want models/hero.glb", ag.Model)
	}
	src, ok := lib.Source("anims/hero.animgraph.yaml")
	if !ok || !bytes.Equal(src, raw) {
		t.Fatalf("Source = (%q, %v), want original bytes", src, ok)
	}
	updated := []byte("type: animgraph\nversion: 1\nmodel: models/hero2.glb\nroot:\n  layers:\n    - name: base\n      clip: Walk\n")
	if reloaded, err := lib.Reload("anims/hero.animgraph.yaml", updated); err != nil || !reloaded {
		t.Fatalf("Reload = (%v, %v)", reloaded, err)
	}
	src2, ok := lib.Source("anims/hero.animgraph.yaml")
	if !ok || !bytes.Equal(src2, updated) {
		t.Fatalf("Source after Reload = (%q, %v), want updated bytes", src2, ok)
	}
	// Mutating the returned slice must not affect the cached copy.
	src2[0] = 'X'
	src3, ok := lib.Source("anims/hero.animgraph.yaml")
	if !ok || !bytes.Equal(src3, updated) {
		t.Fatalf("Source after caller mutation = (%q, %v), want unmodified bytes", src3, ok)
	}
	// Failed Reload preserves the previous resource and raw source bytes.
	if reloaded, err := lib.Reload("anims/hero.animgraph.yaml", []byte("type: animgraph\nversion: 1\nbogus: 1\n")); err == nil || !reloaded {
		t.Fatalf("invalid Reload = (%v, %v), want (true, error)", reloaded, err)
	}
	src4, ok := lib.Source("anims/hero.animgraph.yaml")
	if !ok || !bytes.Equal(src4, updated) {
		t.Fatalf("Source after failed Reload = (%q, %v), want previous bytes", src4, ok)
	}
	// Unloaded path and nil Library return (nil, false).
	if got, ok := lib.Source("anims/missing.animgraph.yaml"); ok || got != nil {
		t.Fatalf("unloaded Source = (%q, %v), want (nil, false)", got, ok)
	}
	var nilLib *resource.Library
	if got, ok := nilLib.Source("anims/hero.animgraph.yaml"); ok || got != nil {
		t.Fatalf("nil Library Source = (%q, %v), want (nil, false)", got, ok)
	}
}

func TestAnimGraphRefusesUnknownFields(t *testing.T) {
	const base = "type: animgraph\nversion: 1\nmodel: models/hero.glb\nparams: [{name: attack, type: trigger}]\nroot:\n  layers:\n"
	for _, tc := range []struct{ name, body string }{
		{"TopLevel", base + "    - name: base\n      clip: Idle\nextraField: 1\n"},
		{"Layer", base + "    - name: base\n      clip: Idle\n      unknownLayerOpt: true\n"},
		{"State", base + "    - name: base\n      machine:\n        entry: idle\n        states:\n          - name: idle\n            clip: Idle\n            badStateKey: 1\n"},
		{"OneShot", base + "    - name: upper\n      oneShot: {clip: Slash, fire: attack, bogus: 1}\n"},
		{"Mask", base + "    - name: base\n      clip: Idle\n      mask: {branch: Spine, weight: 1, bogus: 2}\n"},
		{"Modifier", base + "    - name: base\n      clip: Idle\nmodifiers:\n  - lookAt: {bone: Head, bogus: 1}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := resource.Parse([]byte(tc.body)); err == nil {
				t.Fatal("expected unknown-field parse error, got nil")
			}
		})
	}
}

func TestAnimGraphModifiersRoundTripAndValidation(t *testing.T) {
	const withModifiers = `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: animgraph
version: 1
name: HeroWithModifiers
model: models/hero.glb
params:
  - name: lookWeight
    type: float
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      clip: Idle
modifiers:
  - name: headLook
    influence: 1
    influenceParam: lookWeight
    lookAt:
      bone: Head
      forward:
        - 0
        - 0
        - -1
      up:
        - 0
        - 1
        - 0
      maxYaw: 1.2
      maxPitch: 0.6
      smooth: 8
  - name: leftLeg
    influence: 0.5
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
      iterations: 12
      tolerance: 0.001
      limits:
        - bone: Forearm.R
          axis:
            - 0
            - 0
            - 1
          maxAngle: 2.6
  - name: feet
    footPlacement:
      feet:
        - foot: Foot.L
          poleBone: Knee.L
        - foot: Foot.R
          poleBone: Knee.R
      pelvis: Hips
      rayUp: 0.5
      rayDown: 0.5
      footHeight: 0.05
      maxPelvisOffset: 0.4
      maxFootTilt: 0.7
`
	ag, err := resource.ParseAs[*resource.AnimGraph]([]byte(withModifiers))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	if len(ag.Modifiers) != 4 {
		t.Fatalf("len(Modifiers) = %d, want 4", len(ag.Modifiers))
	}
	encoded1, err := resource.Encode(ag)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	ag2, err := resource.ParseAs[*resource.AnimGraph](encoded1)
	if err != nil {
		t.Fatalf("ParseAs round-trip: %v", err)
	}
	encoded2, err := resource.Encode(ag2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(encoded1, encoded2) {
		t.Fatalf("modifier round-trip changed YAML:\n--- 1 ---\n%s\n--- 2 ---\n%s", encoded1, encoded2)
	}
	if string(encoded1) != withModifiers {
		t.Fatalf("canonical YAML mismatch:\n--- got ---\n%s\n--- want ---\n%s", encoded1, withModifiers)
	}

	const head = "type: animgraph\nversion: 1\nmodel: models/hero.glb\nparams: [{name: w, type: float}, {name: trig, type: trigger}]\nroot:\n  layers:\n    - name: base\n      clip: Idle\nmodifiers:\n"
	for _, tc := range []struct{ name, body, field string }{
		{"NoKind", head + "  - name: empty\n", "modifiers[0]"},
		{"TwoKinds", head + "  - lookAt: {bone: Head}\n    twoBoneIK: {root: A, mid: B, tip: C}\n", "modifiers[0]"},
		{"DupName", head + "  - name: dup\n    lookAt: {bone: Head}\n  - name: dup\n    lookAt: {bone: Neck}\n", "modifiers[1].name"},
		{"BadInfluence", head + "  - influence: 1.5\n    lookAt: {bone: Head}\n", "modifiers[0].influence"},
		{"BadInfluenceParam", head + "  - influenceParam: trig\n    lookAt: {bone: Head}\n", "modifiers[0].influenceParam"},
		{"LookAtNoBone", head + "  - lookAt: {maxYaw: 1}\n", "modifiers[0].lookAt.bone"},
		{"LookAtZeroForward", head + "  - lookAt: {bone: Head, forward: [0, 0, 0]}\n", "modifiers[0].lookAt.forward"},
		{"LookAtBadForwardLen", head + "  - lookAt: {bone: Head, forward: [0, 1]}\n", "modifiers[0].lookAt.forward"},
		{"LookAtBadYaw", head + "  - lookAt: {bone: Head, maxYaw: 4}\n", "modifiers[0].lookAt.maxYaw"},
		{"LookAtBadPitch", head + "  - lookAt: {bone: Head, maxPitch: 2}\n", "modifiers[0].lookAt.maxPitch"},
		{"LookAtNegSmooth", head + "  - lookAt: {bone: Head, smooth: -1}\n", "modifiers[0].lookAt.smooth"},
		{"TwoBoneNoTip", head + "  - twoBoneIK: {root: A, mid: B}\n", "modifiers[0].twoBoneIK.tip"},
		{"ChainBadSolver", head + "  - chainIK: {root: A, tip: B, solver: newton}\n", "modifiers[0].chainIK.solver"},
		{"ChainNegIter", head + "  - chainIK: {root: A, tip: B, iterations: -1}\n", "modifiers[0].chainIK.iterations"},
		{"ChainLimitMinGtMax", head + "  - chainIK: {root: A, tip: B, limits: [{bone: A, minAngle: 2, maxAngle: 1}]}\n", "modifiers[0].chainIK.limits[0].minAngle"},
		{"FootNoFeet", head + "  - footPlacement: {pelvis: Hips}\n", "modifiers[0].footPlacement.foot"},
		{"FootEmptyEntry", head + "  - footPlacement: {feet: [{poleBone: Knee.L}]}\n", "modifiers[0].footPlacement.feet[0].foot"},
		{"FootBadTilt", head + "  - footPlacement: {foot: Foot.L, maxFootTilt: 2}\n", "modifiers[0].footPlacement.maxFootTilt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte(tc.body))
			e, ok := loaderr.As(err)
			if !ok || e.Field != tc.field {
				t.Fatalf("Parse err = %v, want *loaderr.Error at %s", err, tc.field)
			}
		})
	}
}

func TestAnimGraphSpringBonesRoundTripAndValidation(t *testing.T) {
	const canonical = `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: animgraph
version: 1
model: models/avatar.glb
root:
  layers:
    - name: base
      clip: Idle
modifiers:
  - name: hair
    springBones:
      fromGLTF: true
      wind:
        - 0.5
        - 0
        - 0
      chains:
        - name: ponytail
          root: Hair1
          tip: Hair5
          center: Head
          stiffness: 0.8
          drag: 0.4
          gravity:
            - 0
            - -1
            - 0
          radius: 0.02
          rotationAxis:
            - 1
            - 0
            - 0
          joints:
            - bone: Hair4
              stiffness: 0.5
              drag: 0.6
          colliderGroups:
            - head
      colliders:
        - bone: Head
          group: head
          sphere:
            offset:
              - 0
              - 0.08
              - 0
            radius: 0.11
        - bone: Spine
          capsule:
            offset:
              - 0
              - 0
              - 0
            tail:
              - 0
              - 0.3
              - 0
            radius: 0.14
        - bone: Root
          plane:
            offset:
              - 0
              - 0
              - 0
            normal:
              - 0
              - 1
              - 0
`
	ag, err := resource.ParseAs[*resource.AnimGraph]([]byte(canonical))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	encoded1, err := resource.Encode(ag)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	if string(encoded1) != canonical {
		t.Fatalf("canonical mismatch:\n--- got ---\n%s\n--- want ---\n%s", encoded1, canonical)
	}
	ag2, err := resource.ParseAs[*resource.AnimGraph](encoded1)
	if err != nil {
		t.Fatalf("ParseAs 2: %v", err)
	}
	encoded2, err := resource.Encode(ag2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(encoded1, encoded2) {
		t.Fatalf("round-trip drifted:\n%s\nvs\n%s", encoded1, encoded2)
	}

	// Unknown field refused (KnownFields(true)).
	const unknownField = "type: animgraph\nversion: 1\nmodel: models/a.glb\nroot:\n  layers:\n    - name: base\n      clip: Idle\nmodifiers:\n  - springBones:\n      fromGLTF: true\n      bogus: 1\n"
	if _, err := resource.Parse([]byte(unknownField)); err == nil {
		t.Fatal("expected error for unknown field under springBones")
	}

	const head = "type: animgraph\nversion: 1\nmodel: models/a.glb\nroot:\n  layers:\n    - name: base\n      clip: Idle\nmodifiers:\n"
	for _, tc := range []struct{ name, body, field string }{
		{"EmptySpringBones", head + "  - springBones: {}\n", "modifiers[0].springBones.chains"},
		{"RootWithoutTip", head + "  - springBones: {chains: [{root: Hair1}]}\n", "modifiers[0].springBones.chains[0].tip"},
		{"OneJointOnly", head + "  - springBones: {chains: [{joints: [{bone: Hair1}]}]}\n", "modifiers[0].springBones.chains[0].joints"},
		{"DragOutOfRange", head + "  - springBones: {chains: [{root: Hair1, tip: Hair2, drag: 1.5}]}\n", "modifiers[0].springBones.chains[0].drag"},
		{"NegStiffness", head + "  - springBones: {chains: [{root: Hair1, tip: Hair2, stiffness: -1}]}\n", "modifiers[0].springBones.chains[0].stiffness"},
		{"ZeroRotAxis", head + "  - springBones: {chains: [{root: Hair1, tip: Hair2, rotationAxis: [0, 0, 0]}]}\n", "modifiers[0].springBones.chains[0].rotationAxis"},
		{"ColliderNoShape", head + "  - springBones: {fromGLTF: true, colliders: [{bone: Head}]}\n", "modifiers[0].springBones.colliders[0]"},
		{"ColliderTwoShapes", head + "  - springBones: {fromGLTF: true, colliders: [{bone: Head, sphere: {radius: 0.1}, plane: {}}]}\n", "modifiers[0].springBones.colliders[0]"},
		{"PlaneZeroNormal", head + "  - springBones: {fromGLTF: true, colliders: [{bone: Head, plane: {normal: [0, 0, 0]}}]}\n", "modifiers[0].springBones.colliders[0].plane.normal"},
		{"SphereNegRadius", head + "  - springBones: {fromGLTF: true, colliders: [{bone: Head, sphere: {radius: -0.1}}]}\n", "modifiers[0].springBones.colliders[0].sphere.radius"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte(tc.body))
			e, ok := loaderr.As(err)
			if !ok || e.Field != tc.field {
				t.Fatalf("Parse err = %v, want *loaderr.Error at %s", err, tc.field)
			}
		})
	}
}
