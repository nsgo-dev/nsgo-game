package anim3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func approxF32(a, b, eps float32) bool {
	return float32(math.Abs(float64(a-b))) <= eps
}

func approxSlice32(a, b []float32, eps float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !approxF32(a[i], b[i], eps) {
			return false
		}
	}
	return true
}

func makePointerTestDoc() *gltf.Document {
	q0 := math3d.QuatIdentity()
	q90 := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)
	return &gltf.Document{
		Nodes: []gltf.Node{
			{
				Name:        "Root",
				Translation: math3d.Vec3{X: 0, Y: 0, Z: 0},
				Rotation:    q0,
				Scale:       math3d.Vec3One(),
			},
		},
		Materials: []gltf.Material{
			{
				Name:            "Body",
				BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				MetallicFactor:  0.1,
				RoughnessFactor: 0.8,
				EmissiveFactor:  math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2},
				AlphaCutoff:     0.5,
			},
		},
		Lights: []gltf.Light{
			{
				Name:      "Spot",
				Type:      gltf.LightSpot,
				Color:     [3]float32{1, 1, 1},
				Intensity: 2,
				Range:     10,
				InnerCone: 0.2,
				OuterCone: 0.5,
			},
		},
		Cameras: []gltf.Camera{
			{
				Name:  "Cam",
				Type:  gltf.CameraPerspective,
				YFOV:  math.Pi / 3,
				ZNear: 0.1,
				ZFar:  100,
			},
		},
		Animations: []gltf.Animation{
			{
				Name:     "Glow",
				Duration: 2,
				Pointers: []gltf.PointerChannel{
					{
						// LINEAR vec4
						Pointer:       "/materials/0/pbrMetallicRoughness/baseColorFactor",
						Interpolation: gltf.InterpolationLinear,
						Times:         []float32{0, 2},
						Values:        []float32{1, 0, 0, 1, 0, 0, 1, 0.5},
						Stride:        4,
					},
					{
						// STEP scalar
						Pointer:       "/materials/0/pbrMetallicRoughness/metallicFactor",
						Interpolation: gltf.InterpolationStep,
						Times:         []float32{0, 1, 2},
						Values:        []float32{0.2, 0.9, 0.4},
						Stride:        1,
					},
					{
						// CUBICSPLINE scalar: v0=0, b0=3, a1=3, v1=1 over [0, 1]
						// At t=0.5: h00=0.5, h10=0.125, h01=0.5, h11=-0.125 => 0.5*0 + 0.125*3 + 0.5*1 - 0.125*3 = 0.5
						// Use asymmetric tangents: v0=0, b0=4, a1=0, v1=2 over [0, 1]
						// At t=0.5: 0.5*0 + 0.125*4 + 0.5*2 - 0.125*0 = 1.5
						Pointer:       "/extensions/KHR_lights_punctual/lights/0/intensity",
						Interpolation: gltf.InterpolationCubicSpline,
						Times:         []float32{0, 1},
						Values:        []float32{0, 0, 4, 0, 2, 0},
						Stride:        1,
					},
					{
						// Node rotation via KHR_animation_pointer (slerp)
						Pointer:       "/nodes/0/rotation",
						Interpolation: gltf.InterpolationLinear,
						Times:         []float32{0, 2},
						Values:        []float32{q0.X, q0.Y, q0.Z, q0.W, q90.X, q90.Y, q90.Z, q90.W},
						Stride:        4,
					},
				},
			},
			{
				Name:     "Zoom",
				Duration: 1,
				Pointers: []gltf.PointerChannel{
					{
						// Present in both Glow and Zoom
						Pointer:       "/materials/0/pbrMetallicRoughness/baseColorFactor",
						Interpolation: gltf.InterpolationLinear,
						Times:         []float32{0, 1},
						Values:        []float32{0, 1, 0, 1, 0, 1, 0, 1},
						Stride:        4,
					},
					{
						// Present ONLY in Zoom (missing in Glow)
						Pointer:       "/cameras/0/perspective/yfov",
						Interpolation: gltf.InterpolationLinear,
						Times:         []float32{0, 1},
						Values:        []float32{math.Pi / 6, math.Pi / 6},
						Stride:        1,
					},
				},
			},
		},
	}
}

func TestPlayerPointerInterpolationCrossfadeAndNoDocMutation(t *testing.T) {
	doc := makePointerTestDoc()
	origBase := doc.Materials[0].BaseColorFactor
	origMetal := doc.Materials[0].MetallicFactor
	origIntensity := doc.Lights[0].Intensity
	origFOV := doc.Cameras[0].YFOV
	origRot := doc.Nodes[0].Rotation

	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	if err := player.PlayByName("Glow"); err != nil {
		t.Fatalf("PlayByName(Glow): %v", err)
	}
	if player.Duration() != 2*time.Second {
		t.Fatalf("Duration = %v, want 2s", player.Duration())
	}

	// Evaluate at t=0.5s:
	// - baseColorFactor (LINEAR): lerp([1,0,0,1], [0,0,1,0.5], 0.25) = [0.75, 0, 0.25, 0.875]
	// - metallicFactor (STEP): holds 0.2 until t=1.0
	// - light intensity (CUBICSPLINE): 1.5 at t=0.5
	// - node 0 rotation (slerp): 22.5 degrees around Y
	player.Seek(500 * time.Millisecond)
	if got, ok := player.PointerValue("/materials/0/pbrMetallicRoughness/baseColorFactor"); !ok || !approxSlice32(got, []float32{0.75, 0, 0.25, 0.875}, 1e-5) {
		t.Fatalf("baseColorFactor @0.5s = %v (%v), want [0.75 0 0.25 0.875]", got, ok)
	}
	if got, ok := player.PointerValue("/materials/0/pbrMetallicRoughness/metallicFactor"); !ok || !approxSlice32(got, []float32{0.2}, 1e-5) {
		t.Fatalf("metallicFactor @0.5s = %v (%v), want [0.2]", got, ok)
	}
	if got, ok := player.PointerValue("/extensions/KHR_lights_punctual/lights/0/intensity"); !ok || !approxSlice32(got, []float32{1.5}, 1e-5) {
		t.Fatalf("intensity @0.5s = %v (%v), want [1.5]", got, ok)
	}
	wantQ := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/8)
	if !player.LocalTransform(0).Rot.ApproxEqual(wantQ, 1e-5) {
		t.Fatalf("node 0 rot @0.5s = %v, want %v", player.LocalTransform(0).Rot, wantQ)
	}

	// STEP flips at t=1.0s
	player.Seek(time.Second)
	if got, ok := player.PointerValue("/materials/0/pbrMetallicRoughness/metallicFactor"); !ok || !approxSlice32(got, []float32{0.9}, 1e-5) {
		t.Fatalf("metallicFactor @1.0s = %v (%v), want [0.9]", got, ok)
	}

	// Crossfade from Glow (at t=1.0s) into Zoom over 1s.
	// At alpha=0.5 (after 500ms step):
	// - Glow is at t=1.5s: baseColorFactor=[0.25, 0, 0.75, 0.625], metallicFactor=0.9 (STEP), intensity=2.0 (clamped at t>=1), yfov=rest(pi/3)
	// - Zoom is at t=0.5s: baseColorFactor=[0, 1, 0, 1], metallicFactor=rest(0.1), intensity=rest(2.0), yfov=pi/6
	// Blended @0.5:
	// - baseColorFactor = [0.125, 0.5, 0.375, 0.8125]
	// - metallicFactor = lerp(0.9, 0.1, 0.5) = 0.5  (missing in Zoom fades smoothly to rest!)
	// - yfov = lerp(pi/3, pi/6, 0.5) = pi/4         (missing in Glow fades smoothly from rest!)
	if err := player.CrossfadeByName("Zoom", time.Second); err != nil {
		t.Fatalf("CrossfadeByName(Zoom): %v", err)
	}
	player.Step(500 * time.Millisecond)
	if got, _ := player.PointerValue("/materials/0/pbrMetallicRoughness/baseColorFactor"); !approxSlice32(got, []float32{0.125, 0.5, 0.375, 0.8125}, 1e-5) {
		t.Fatalf("crossfade @0.5 baseColorFactor = %v, want [0.125 0.5 0.375 0.8125]", got)
	}
	if got, _ := player.PointerValue("/materials/0/pbrMetallicRoughness/metallicFactor"); !approxSlice32(got, []float32{0.5}, 1e-5) {
		t.Fatalf("crossfade @0.5 metallicFactor = %v, want [0.5]", got)
	}
	if got, _ := player.PointerValue("/cameras/0/perspective/yfov"); !approxSlice32(got, []float32{math.Pi / 4}, 1e-5) {
		t.Fatalf("crossfade @0.5 yfov = %v, want [%v]", got, float32(math.Pi/4))
	}

	// Complete crossfade -> metallicFactor cleanly reaches doc rest (0.1), yfov reaches pi/6.
	player.Step(600 * time.Millisecond)
	if player.IsCrossfading() {
		t.Fatal("expected crossfade to complete")
	}
	if got, _ := player.PointerValue("/materials/0/pbrMetallicRoughness/metallicFactor"); !approxSlice32(got, []float32{0.1}, 1e-5) {
		t.Fatalf("post-crossfade metallicFactor = %v, want rest [0.1]", got)
	}
	if got, _ := player.PointerValue("/cameras/0/perspective/yfov"); !approxSlice32(got, []float32{math.Pi / 6}, 1e-5) {
		t.Fatalf("post-crossfade yfov = %v, want [%v]", got, float32(math.Pi/6))
	}

	// Pose.Pointers and PointerPose both expose deterministic samples.
	pose := player.Pose()
	if len(pose.Pointers) != len(player.PointerPose()) || len(pose.PointerSamples()) != len(player.PointerPose()) {
		t.Fatalf("Pose.Pointers count %d != PointerPose count %d", len(pose.Pointers), len(player.PointerPose()))
	}

	// Stop restores all pointers to doc rest values.
	player.Stop()
	if got, _ := player.PointerValue("/cameras/0/perspective/yfov"); !approxSlice32(got, []float32{math.Pi / 3}, 1e-5) {
		t.Fatalf("Stop yfov = %v, want rest [%v]", got, float32(math.Pi/3))
	}

	// Verify *gltf.Document was never mutated.
	if doc.Materials[0].BaseColorFactor != origBase ||
		doc.Materials[0].MetallicFactor != origMetal ||
		doc.Lights[0].Intensity != origIntensity ||
		doc.Cameras[0].YFOV != origFOV ||
		doc.Nodes[0].Rotation != origRot {
		t.Fatal("Player mutated *gltf.Document")
	}
}

func TestSubclipExactBoundariesEventsAndErrors(t *testing.T) {
	doc := makePointerTestDoc()
	// Add a TRS track + morph track + events on animation 0.
	q0 := math3d.QuatIdentity()
	q90 := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2)
	doc.Animations[0].Channels = []gltf.AnimationChannel{
		{
			TargetNode:    0,
			Path:          gltf.PathTranslation,
			Interpolation: gltf.InterpolationLinear,
			Times:         []float32{0, 2},
			Values:        []float32{0, 0, 0, 10, 20, 30},
			Stride:        3,
		},
		{
			TargetNode:    0,
			Path:          gltf.PathRotation,
			Interpolation: gltf.InterpolationLinear,
			Times:         []float32{0, 2},
			Values:        []float32{q0.X, q0.Y, q0.Z, q0.W, q90.X, q90.Y, q90.Z, q90.W},
			Stride:        4,
		},
		{
			TargetNode:    0,
			Path:          gltf.PathWeights,
			Interpolation: gltf.InterpolationLinear,
			Times:         []float32{0, 2},
			Values:        []float32{0, 1, 1, 0},
			Stride:        2,
		},
	}

	clip, err := anim3d.ClipFromGLTF(doc, 0)
	if err != nil {
		t.Fatalf("ClipFromGLTF: %v", err)
	}
	clip.AddEvent(anim3d.ClipEvent{Time: 0.1, Name: "before"})
	clip.AddEvent(anim3d.ClipEvent{Time: 0.25, Name: "start_edge", Data: map[string]any{"k": 1}})
	clip.AddEvent(anim3d.ClipEvent{Time: 0.75, Name: "middle"})
	clip.AddEvent(anim3d.ClipEvent{Time: 1.25, Name: "end_edge"})
	clip.AddEvent(anim3d.ClipEvent{Time: 1.8, Name: "after"})

	sub, err := anim3d.Subclip(clip, "GlowSlice", 0.25, 1.25)
	if err != nil {
		t.Fatalf("Subclip: %v", err)
	}
	if sub.Name != "GlowSlice" || sub.Duration != time.Second {
		t.Fatalf("subclip header = (%q, %v), want (GlowSlice, 1s)", sub.Name, sub.Duration)
	}

	// Sample at multiple points in [0, 1s] and verify exact match against original at [0.25s, 1.25s],
	// including LINEAR TRS/morph/pointer, STEP pointer, and CUBICSPLINE pointer!
	for _, uSec := range []float64{0, 0.15, 0.25, 0.5, 0.74, 0.75, 0.9, 1.0} {
		origPose := clip.Sample(time.Duration((0.25 + uSec) * float64(time.Second)))
		subPose := sub.Sample(time.Duration(uSec * float64(time.Second)))
		if !origPose.Joints[0].ApproxEqual(subPose.Joints[0], 1e-4) {
			t.Fatalf("u=%.2f joint 0 = %+v, want %+v", uSec, subPose.Joints[0], origPose.Joints[0])
		}
		if !approxSlice32(origPose.Morphs[0].Weights, subPose.Morphs[0].Weights, 1e-4) {
			t.Fatalf("u=%.2f morphs = %v, want %v", uSec, subPose.Morphs[0].Weights, origPose.Morphs[0].Weights)
		}
		for ptr, want := range origPose.Pointers {
			got, ok := subPose.Pointers[ptr]
			if !ok || !approxSlice32(got.Values, want.Values, 1e-4) {
				t.Fatalf("u=%.2f pointer %q = %v (%v), want %v", uSec, ptr, got.Values, ok, want.Values)
			}
		}
	}

	// Verify events shifted and clipped cleanly, without mutating original clip.
	if len(sub.Events) != 3 {
		t.Fatalf("sub.Events = %+v, want 3 events", sub.Events)
	}
	wantEvents := []struct {
		name string
		at   float32
	}{
		{"start_edge", 0},
		{"middle", 0.5},
		{"end_edge", 1.0},
	}
	for i, w := range wantEvents {
		if sub.Events[i].Name != w.name || !approxF32(sub.Events[i].Time, w.at, 1e-5) {
			t.Fatalf("sub.Events[%d] = %+v, want (%q, %v)", i, sub.Events[i], w.name, w.at)
		}
	}
	sub.Events[0].Data["k"] = 999
	if clip.Events[1].Data["k"] != 1 {
		t.Fatal("mutating subclip event data mutated source clip")
	}

	// Reject invalid bounds and bad inputs.
	badCases := []struct {
		name  string
		clip  *anim3d.Clip
		start float32
		end   float32
	}{
		{"nil clip", nil, 0, 1},
		{"negative start", clip, -0.1, 1},
		{"start equals end", clip, 0.5, 0.5},
		{"start greater than end", clip, 1.0, 0.5},
		{"end past duration", clip, 0.5, 2.5},
		{"start at duration", clip, 2.0, 2.5},
		{"nan start", clip, float32(math.NaN()), 1},
		{"inf end", clip, 0, float32(math.Inf(1))},
	}
	for _, tc := range badCases {
		if _, err := anim3d.Subclip(tc.clip, "bad", tc.start, tc.end); err == nil {
			t.Errorf("Subclip(%s) succeeded, want error", tc.name)
		}
	}
}

func TestMakeClipAdditiveReproducesOriginalPose(t *testing.T) {
	// Non-commuting rotations + translation + non-uniform scale + pointers (LINEAR & CUBICSPLINE).
	refRot := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.7)
	midRot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 1.1).Mul(refRot).Norm()
	endRot := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, -0.9).Mul(midRot).Norm()

	clip := &anim3d.Clip{
		Name:       "Recoil",
		Duration:   time.Second,
		JointCount: 2,
		Tracks: []anim3d.JointTrack{
			{
				JointIndex: 1,
				Translations: []anim3d.Vec3Keyframe{
					{Time: 0, Value: math3d.Vec3{X: 1, Y: 2, Z: 3}},
					{Time: 500 * time.Millisecond, Value: math3d.Vec3{X: 2, Y: 4, Z: 1}},
					{Time: time.Second, Value: math3d.Vec3{X: 1.5, Y: 2.5, Z: 3.5}},
				},
				Rotations: []anim3d.QuatKeyframe{
					{Time: 0, Value: refRot},
					{Time: 500 * time.Millisecond, Value: midRot},
					{Time: time.Second, Value: endRot},
				},
				Scales: []anim3d.Vec3Keyframe{
					{Time: 0, Value: math3d.Vec3{X: 2, Y: 0.5, Z: 1.5}},
					{Time: time.Second, Value: math3d.Vec3{X: 4, Y: 1.5, Z: 3}},
				},
			},
		},
		Pointers: []gltf.PointerChannel{
			{
				Pointer:       "/materials/0/emissiveFactor",
				Interpolation: gltf.InterpolationLinear,
				Times:         []float32{0, 1},
				Values:        []float32{0.2, 0.4, 0.6, 1.0, 0.8, 0.2},
				Stride:        3,
			},
			{
				Pointer:       "/extensions/KHR_lights_punctual/lights/0/intensity",
				Interpolation: gltf.InterpolationCubicSpline,
				Times:         []float32{0, 1},
				Values:        []float32{0, 2, 4, 0, 5, 0},
				Stride:        1,
			},
		},
	}

	// Self-referenced at t=0.
	addClip, err := anim3d.MakeClipAdditive(clip, 0)
	if err != nil {
		t.Fatalf("MakeClipAdditive: %v", err)
	}
	refPose := clip.Sample(0)

	for _, frac := range []float64{0, 0.25, 0.5, 0.75, 1.0} {
		at := time.Duration(frac * float64(time.Second))
		want := clip.Sample(at)
		got := anim3d.ApplyAdditivePose(refPose, addClip.Sample(at), 1, nil)
		for j := range want.Joints {
			if !got.Joints[j].ApproxEqual(want.Joints[j], 1e-4) {
				t.Fatalf("frac=%.2f joint %d: got %+v, want %+v", frac, j, got.Joints[j], want.Joints[j])
			}
		}
		for ptr, wp := range want.Pointers {
			gp, ok := got.Pointers[ptr]
			if !ok || !approxSlice32(gp.Values, wp.Values, 1e-4) {
				t.Fatalf("frac=%.2f pointer %q: got %v (%v), want %v", frac, ptr, gp.Values, ok, wp.Values)
			}
		}
	}

	// Explicit separate reference clip at refTime=0.5s.
	refClip := &anim3d.Clip{
		Name:       "Base",
		Duration:   time.Second,
		JointCount: 2,
		Tracks: []anim3d.JointTrack{
			{
				JointIndex:   1,
				Translations: []anim3d.Vec3Keyframe{{Time: 0, Value: math3d.Vec3{X: -1, Y: 0, Z: 2}}},
				Rotations:    []anim3d.QuatKeyframe{{Time: 0, Value: math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5)}},
				Scales:       []anim3d.Vec3Keyframe{{Time: 0, Value: math3d.Vec3{X: 1, Y: 2, Z: 1}}},
			},
		},
		Pointers: []gltf.PointerChannel{
			{
				Pointer:       "/materials/0/emissiveFactor",
				Interpolation: gltf.InterpolationLinear,
				Times:         []float32{0},
				Values:        []float32{0.1, 0.1, 0.1},
				Stride:        3,
			},
		},
	}
	addFromRef, err := anim3d.MakeClipAdditive(clip, 0.5, refClip)
	if err != nil {
		t.Fatalf("MakeClipAdditive(refClip): %v", err)
	}
	basePose := refClip.Sample(500 * time.Millisecond)
	composed := anim3d.ApplyAdditivePose(basePose, addFromRef.Sample(500*time.Millisecond), 1, nil)
	wantMid := clip.Sample(500 * time.Millisecond)
	if !composed.Joints[1].ApproxEqual(wantMid.Joints[1], 1e-4) {
		t.Fatalf("explicit refClip compose joint 1 = %+v, want %+v", composed.Joints[1], wantMid.Joints[1])
	}
	if !approxSlice32(composed.Pointers["/materials/0/emissiveFactor"].Values, wantMid.Pointers["/materials/0/emissiveFactor"].Values, 1e-4) {
		t.Fatalf("explicit refClip compose pointer = %v, want %v", composed.Pointers["/materials/0/emissiveFactor"].Values, wantMid.Pointers["/materials/0/emissiveFactor"].Values)
	}

	// Error cases.
	if _, err := anim3d.MakeClipAdditive(nil, 0); err == nil {
		t.Error("MakeClipAdditive(nil) succeeded, want error")
	}
	if _, err := anim3d.MakeClipAdditive(clip, -1); err == nil {
		t.Error("MakeClipAdditive(negative refTime) succeeded, want error")
	}
	if _, err := anim3d.MakeClipAdditive(clip, float32(math.NaN())); err == nil {
		t.Error("MakeClipAdditive(NaN) succeeded, want error")
	}
	if _, err := anim3d.MakeClipAdditive(clip, 0, refClip, refClip); err == nil {
		t.Error("MakeClipAdditive(two refClips) succeeded, want error")
	}
}

func TestLoopPingPongPlayerClipAndEvents(t *testing.T) {
	// 1. Player LoopPingPong + backward compatibility with SetLoop / LoopMode.
	doc := &gltf.Document{
		Nodes: []gltf.Node{{Name: "Mover", Translation: math3d.Vec3Zero(), Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		Animations: []gltf.Animation{{
			Name:     "Slide",
			Duration: 1,
			Channels: []gltf.AnimationChannel{{
				TargetNode:    0,
				Path:          gltf.PathTranslation,
				Interpolation: gltf.InterpolationLinear,
				Times:         []float32{0, 1},
				Values:        []float32{0, 0, 0, 10, 0, 0},
				Stride:        3,
			}},
		}},
	}
	p, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	if !p.Loop() || p.LoopMode() != anim3d.LoopRepeat {
		t.Fatalf("default loop = (%v, %v), want (true, repeat)", p.Loop(), p.LoopMode())
	}
	p.SetLoop(false)
	if p.Loop() || p.LoopMode() != anim3d.LoopOnce {
		t.Fatalf("SetLoop(false) = (%v, %v), want (false, once)", p.Loop(), p.LoopMode())
	}
	p.SetLoopMode(anim3d.LoopPingPong)
	if !p.Loop() || p.LoopMode() != anim3d.LoopPingPong {
		t.Fatalf("SetLoopMode(LoopPingPong) = (%v, %v), want (true, pingPong)", p.Loop(), p.LoopMode())
	}
	if err := p.Play(0); err != nil {
		t.Fatalf("Play: %v", err)
	}

	steps := []struct {
		dt    time.Duration
		wantT time.Duration
		wantX float32
	}{
		{250 * time.Millisecond, 250 * time.Millisecond, 2.5},
		{500 * time.Millisecond, 750 * time.Millisecond, 7.5},
		{500 * time.Millisecond, 750 * time.Millisecond, 7.5}, // bounced past 1.0s to 1.25s -> 0.75s!
		{500 * time.Millisecond, 250 * time.Millisecond, 2.5}, // 1.75s -> 0.25s
		{500 * time.Millisecond, 250 * time.Millisecond, 2.5}, // 2.25s -> 0.25s forward again!
	}
	for i, s := range steps {
		p.Step(s.dt)
		if p.Time() != s.wantT || !approxF32(p.LocalTransform(0).Pos.X, s.wantX, 1e-4) {
			t.Fatalf("step %d: Time=%v X=%v, want (%v, %v)", i, p.Time(), p.LocalTransform(0).Pos.X, s.wantT, s.wantX)
		}
		if !p.Playing() {
			t.Fatalf("step %d: PingPong stopped playing unexpectedly", i)
		}
	}

	// Zero speed freezes time in PingPong.
	p.SetSpeed(0)
	p.Step(500 * time.Millisecond)
	if p.Time() != 250*time.Millisecond {
		t.Fatalf("speed=0 moved Time to %v, want 250ms", p.Time())
	}

	// Negative speed reverses along the ping-pong curve smoothly.
	p.SetSpeed(-1)
	p.Step(500 * time.Millisecond) // phase 0.25 -> -0.25 = 1.75 => time 0.25 (on reverse leg)
	if p.Time() != 250*time.Millisecond || !approxF32(p.LocalTransform(0).Pos.X, 2.5, 1e-4) {
		t.Fatalf("negative speed ping-pong: Time=%v X=%v, want (250ms, 2.5)", p.Time(), p.LocalTransform(0).Pos.X)
	}
	p.Step(250 * time.Millisecond) // phase 1.75 -> 1.50 => time 0.50
	if p.Time() != 500*time.Millisecond || !approxF32(p.LocalTransform(0).Pos.X, 5.0, 1e-4) {
		t.Fatalf("negative speed ping-pong step 2: Time=%v X=%v, want (500ms, 5.0)", p.Time(), p.LocalTransform(0).Pos.X)
	}

	// 2. Clip & StateMachine LoopPingPong + Event firing across reversals (step-size invariant!).
	clip := &anim3d.Clip{
		Name:       "Bounce",
		Duration:   time.Second,
		LoopMode:   anim3d.LoopPingPong,
		JointCount: 1,
		Tracks: []anim3d.JointTrack{{
			JointIndex: 0,
			Translations: []anim3d.Vec3Keyframe{
				{Time: 0, Value: math3d.Vec3{X: 0}},
				{Time: time.Second, Value: math3d.Vec3{X: 10}},
			},
		}},
		Events: []anim3d.ClipEvent{
			{Time: 0.0, Name: "start"},
			{Time: 0.3, Name: "a"},
			{Time: 0.7, Name: "b"},
			{Time: 1.0, Name: "end"},
		},
	}

	if got := clip.Sample(1250 * time.Millisecond).Joints[0].Pos.X; !approxF32(got, 7.5, 1e-4) {
		t.Fatalf("Clip.Sample(1.25s) X = %v, want 7.5", got)
	}

	// Ten 0.2s steps across a full 2.0s cycle, then one more 0.2s step into cycle 2.
	sm := anim3d.NewStateMachine("bounce")
	sm.AddState(anim3d.State{Name: "bounce", Clip: clip})
	var firedStepped []string
	sm.OnEvent(func(ev anim3d.FiredEvent) {
		firedStepped = append(firedStepped, ev.Event.Name)
	})
	for range 10 {
		sm.Update(200 * time.Millisecond)
	}
	wantCycle := []string{"start", "a", "b", "end", "b", "a"}
	if len(firedStepped) != len(wantCycle) {
		t.Fatalf("stepped cycle fired %v, want %v", firedStepped, wantCycle)
	}
	for i := range wantCycle {
		if firedStepped[i] != wantCycle[i] {
			t.Fatalf("stepped cycle[%d] = %q, want %q (all: %v)", i, firedStepped[i], wantCycle[i], firedStepped)
		}
	}
	// Advancing into cycle 2 fires "start" once (no double fire at seam).
	sm.Update(200 * time.Millisecond)
	if len(firedStepped) != 7 || firedStepped[6] != "start" {
		t.Fatalf("cycle 2 entry fired %v, want trailing 'start'", firedStepped)
	}

	// Single 2.0s giant step must fire the exact same event sequence as ten 0.2s steps.
	smBig := anim3d.NewStateMachine("bounce")
	smBig.AddState(anim3d.State{Name: "bounce", Clip: clip})
	var firedBig []string
	smBig.OnEvent(func(ev anim3d.FiredEvent) {
		firedBig = append(firedBig, ev.Event.Name)
	})
	smBig.Update(2 * time.Second)
	if len(firedBig) != len(wantCycle) {
		t.Fatalf("giant step fired %v, want %v", firedBig, wantCycle)
	}
	for i := range wantCycle {
		if firedBig[i] != wantCycle[i] {
			t.Fatalf("giant step[%d] = %q, want %q", i, firedBig[i], wantCycle[i])
		}
	}

	// Negative speed in StateMachine with LoopPingPong:
	// Stepping backward from phase 0 by -2.0s reverses phase 0 -> -2.0 (mirrored 2.0 -> 4.0):
	// traverses 0 -> 1.0 -> 0 with events [start, a, b, end, b, a].
	smRev := anim3d.NewStateMachine("bounce")
	smRev.AddState(anim3d.State{Name: "bounce", Clip: clip, Speed: -1})
	var firedRev []string
	smRev.OnEvent(func(ev anim3d.FiredEvent) {
		firedRev = append(firedRev, ev.Event.Name)
	})
	for range 10 {
		smRev.Update(200 * time.Millisecond)
	}
	if len(firedRev) != len(wantCycle) {
		t.Fatalf("reverse ping-pong fired %v, want %v", firedRev, wantCycle)
	}
	for i := range wantCycle {
		if firedRev[i] != wantCycle[i] {
			t.Fatalf("reverse ping-pong[%d] = %q, want %q (all: %v)", i, firedRev[i], wantCycle[i], firedRev)
		}
	}
}

func TestBlendSpace1DAnd2DLoopPingPongAndEvents(t *testing.T) {
	clip := &anim3d.Clip{
		Name:       "Osc",
		Duration:   time.Second,
		LoopMode:   anim3d.LoopPingPong,
		JointCount: 1,
		Tracks: []anim3d.JointTrack{{
			JointIndex: 0,
			Translations: []anim3d.Vec3Keyframe{
				{Time: 0, Value: math3d.Vec3{X: 0}},
				{Time: time.Second, Value: math3d.Vec3{X: 10}},
			},
			Rotations: []anim3d.QuatKeyframe{{Time: 0, Value: math3d.QuatIdentity()}},
			Scales:    []anim3d.Vec3Keyframe{{Time: 0, Value: math3d.Vec3One()}},
		}},
		Events: []anim3d.ClipEvent{
			{Time: 0.25, Name: "early"},
			{Time: 0.75, Name: "late"},
		},
	}

	// BlendSpace1D: stepping past phase 1.0 must traverse the reverse pass [1.0, 2.0) rather than wrapping back to 0.
	bs1 := anim3d.NewBlendSpace1D(anim3d.BlendSample1D{Param: 0, Clip: clip})
	if p := bs1.Evaluate(0, 1.25); !(math.Abs(float64(p.Joints[0].Pos.X-7.5)) <= 1e-3) {
		t.Fatalf("BlendSpace1D.Evaluate(1.25) X = %v, want 7.5 (reverse pass)", p.Joints[0].Pos.X)
	}
	sm1 := anim3d.NewStateMachine("osc")
	sm1.AddState(anim3d.State{Name: "osc", Blend1D: bs1})
	var ev1 []string
	sm1.OnEvent(func(ev anim3d.FiredEvent) { ev1 = append(ev1, ev.Event.Name) })
	var xs1 []float32
	for range 8 {
		pose := sm1.Update(250 * time.Millisecond)
		xs1 = append(xs1, pose.Joints[0].Pos.X)
	}
	wantX := []float32{2.5, 5, 7.5, 10, 7.5, 5, 2.5, 0}
	for i, want := range wantX {
		if !(math.Abs(float64(xs1[i]-want)) <= 1e-2) {
			t.Fatalf("BlendSpace1D step %d X = %v, want %v (all: %v)", i, xs1[i], want, xs1)
		}
	}
	wantEv := []string{"early", "late", "late", "early"}
	if len(ev1) != len(wantEv) {
		t.Fatalf("BlendSpace1D ping-pong events = %v, want %v", ev1, wantEv)
	}
	for i := range wantEv {
		if ev1[i] != wantEv[i] {
			t.Fatalf("BlendSpace1D event[%d] = %q, want %q (all: %v)", i, ev1[i], wantEv[i], ev1)
		}
	}

	// BlendSpace2D: same ping-pong trajectory and events.
	bs2 := anim3d.NewBlendSpace2D(anim3d.BlendSample2D{X: 0, Y: 0, Clip: clip})
	if p := bs2.Evaluate(0, 0, 1.25); !(math.Abs(float64(p.Joints[0].Pos.X-7.5)) <= 1e-3) {
		t.Fatalf("BlendSpace2D.Evaluate(1.25) X = %v, want 7.5 (reverse pass)", p.Joints[0].Pos.X)
	}
	sm2 := anim3d.NewStateMachine("osc2")
	sm2.AddState(anim3d.State{Name: "osc2", Blend2D: bs2})
	var ev2 []string
	sm2.OnEvent(func(ev anim3d.FiredEvent) { ev2 = append(ev2, ev.Event.Name) })
	for i, want := range wantX {
		pose := sm2.Update(250 * time.Millisecond)
		if !(math.Abs(float64(pose.Joints[0].Pos.X-want)) <= 1e-2) {
			t.Fatalf("BlendSpace2D step %d X = %v, want %v", i, pose.Joints[0].Pos.X, want)
		}
	}
	if len(ev2) != len(wantEv) {
		t.Fatalf("BlendSpace2D ping-pong events = %v, want %v", ev2, wantEv)
	}
	for i := range wantEv {
		if ev2[i] != wantEv[i] {
			t.Fatalf("BlendSpace2D event[%d] = %q, want %q (all: %v)", i, ev2[i], wantEv[i], ev2)
		}
	}
}

func TestSubclipCubicSplineClampedHoldsZeroUnusedEndpointTangents(t *testing.T) {
	// Original CUBICSPLINE keys live on [1.0, 2.0] with huge unused inTan on key 0 and unused outTan on key 1.
	doc := &gltf.Document{
		Nodes: []gltf.Node{{Name: "Root", Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Materials: []gltf.Material{{
			Name:           "M",
			MetallicFactor: 0.2,
		}},
		Animations: []gltf.Animation{{
			Name:     "CubicHold",
			Duration: 3.0,
			Pointers: []gltf.PointerChannel{{
				Pointer:       "/materials/0/pbrMetallicRoughness/metallicFactor",
				Interpolation: gltf.InterpolationCubicSpline,
				Times:         []float32{1.0, 2.0},
				// key0: (unused inTan=10, val=0.2, outTan=0.8), key1: (inTan=0.8, val=0.8, unused outTan=10)
				Values: []float32{10, 0.2, 0.8, 0.8, 0.8, 10},
				Stride: 1,
			}},
		}},
	}
	clip, err := anim3d.ClipFromGLTF(doc, 0)
	if err != nil {
		t.Fatalf("ClipFromGLTF: %v", err)
	}
	sub, err := anim3d.Subclip(clip, "Wide", 0.0, 3.0)
	if err != nil {
		t.Fatalf("Subclip: %v", err)
	}

	// Pre-hold [0, 1s] must stay flat at 0.2; post-hold [2s, 3s] must stay flat at 0.8.
	for _, ts := range []float32{0.0, 0.25, 0.5, 0.75, 1.0} {
		got := sub.Sample(time.Duration(ts * float32(time.Second))).Pointers["/materials/0/pbrMetallicRoughness/metallicFactor"].Values[0]
		if !(math.Abs(float64(got-0.2)) <= 1e-4) {
			t.Fatalf("subclip pre-hold @%.2fs = %v, want constant 0.2", ts, got)
		}
	}
	for _, ts := range []float32{2.0, 2.25, 2.5, 2.75, 3.0} {
		got := sub.Sample(time.Duration(ts * float32(time.Second))).Pointers["/materials/0/pbrMetallicRoughness/metallicFactor"].Values[0]
		if !(math.Abs(float64(got-0.8)) <= 1e-4) {
			t.Fatalf("subclip post-hold @%.2fs = %v, want constant 0.8", ts, got)
		}
	}
	// Interior [1s, 2s] must still match the original curve exactly.
	for _, ts := range []float32{1.25, 1.5, 1.75} {
		dur := time.Duration(ts * float32(time.Second))
		want := clip.Sample(dur).Pointers["/materials/0/pbrMetallicRoughness/metallicFactor"].Values[0]
		got := sub.Sample(dur).Pointers["/materials/0/pbrMetallicRoughness/metallicFactor"].Values[0]
		if !(math.Abs(float64(got-want)) <= 1e-4) {
			t.Fatalf("subclip interior @%.2fs = %v, want %v", ts, got, want)
		}
	}
}

func TestPlayerPointerPoseAgreesWithChannelsWhenAnotherAnimTargetsSameNode(t *testing.T) {
	doc := &gltf.Document{
		Meshes: []gltf.Mesh{{Name: "M", Weights: []float32{0, 0}}},
		Nodes: []gltf.Node{{
			Name:        "N0",
			Mesh:        0,
			Translation: math3d.Vec3{X: 0, Y: 0, Z: 0},
			Rotation:    math3d.QuatIdentity(),
			Scale:       math3d.Vec3One(),
		}},
		Animations: []gltf.Animation{
			{
				Name:     "ViaChannels",
				Duration: 1,
				Channels: []gltf.AnimationChannel{
					{TargetNode: 0, Path: gltf.PathTranslation, Interpolation: gltf.InterpolationLinear, Times: []float32{0, 1}, Values: []float32{10, 0, 0, 10, 0, 0}, Stride: 3},
					{TargetNode: 0, Path: gltf.PathWeights, Interpolation: gltf.InterpolationLinear, Times: []float32{0, 1}, Values: []float32{0.6, 0.2, 0.6, 0.2}, Stride: 2},
				},
			},
			{
				Name:     "ViaPointers",
				Duration: 1,
				Pointers: []gltf.PointerChannel{
					{Pointer: "/nodes/0/translation", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 1}, Values: []float32{20, 0, 0, 20, 0, 0}, Stride: 3},
					{Pointer: "/nodes/0/weights", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 1}, Values: []float32{0.2, 0.8, 0.2, 0.8}, Stride: 2},
				},
			},
		},
	}

	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	if err := player.PlayByName("ViaChannels"); err != nil {
		t.Fatalf("PlayByName: %v", err)
	}
	player.Seek(500 * time.Millisecond)

	// Playing ViaChannels must reflect Channels' translation & weights in PointerValue (not stale rest 0).
	posPtr, ok := player.PointerValue("/nodes/0/translation")
	if !ok || len(posPtr) != 3 || !(math.Abs(float64(posPtr[0]-10)) <= 1e-4) {
		t.Fatalf("ViaChannels /nodes/0/translation = %v (ok=%v), want [10 0 0]", posPtr, ok)
	}
	wPtr, ok := player.PointerValue("/nodes/0/weights")
	if !ok || len(wPtr) != 2 || !(math.Abs(float64(wPtr[0]-0.6)) <= 1e-4) || !(math.Abs(float64(wPtr[1]-0.2)) <= 1e-4) {
		t.Fatalf("ViaChannels /nodes/0/weights = %v (ok=%v), want [0.6 0.2]", wPtr, ok)
	}

	// Crossfade ViaChannels -> ViaPointers halfway must blend 10 -> 20 to 15 in both LocalTransform and PointerValue.
	if err := player.CrossfadeByName("ViaPointers", time.Second); err != nil {
		t.Fatalf("CrossfadeByName: %v", err)
	}
	player.Step(500 * time.Millisecond)
	posPtr, _ = player.PointerValue("/nodes/0/translation")
	if !(math.Abs(float64(posPtr[0]-15)) <= 1e-3) || !(math.Abs(float64(player.LocalTransform(0).Pos.X-15)) <= 1e-3) {
		t.Fatalf("crossfade halfway: ptr=%v local=%v, want X=15", posPtr, player.LocalTransform(0).Pos)
	}
	wPtr, _ = player.PointerValue("/nodes/0/weights")
	if !(math.Abs(float64(wPtr[0]-0.4)) <= 1e-3) || !(math.Abs(float64(wPtr[1]-0.5)) <= 1e-3) {
		t.Fatalf("crossfade halfway weights = %v, want [0.4 0.5]", wPtr)
	}
}

func TestMakeClipAdditivePreservesPointerRestAndMorphRest(t *testing.T) {
	doc := &gltf.Document{
		Meshes:    []gltf.Mesh{{Name: "Head", Weights: []float32{0.3}}},
		Nodes:     []gltf.Node{{Name: "Head", Mesh: 0, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		Materials: []gltf.Material{{Name: "Mat", MetallicFactor: 0.4}},
		Animations: []gltf.Animation{{
			Name:     "Glow",
			Duration: 1,
			Channels: []gltf.AnimationChannel{{
				TargetNode: 0, Path: gltf.PathWeights, Interpolation: gltf.InterpolationLinear,
				Times: []float32{0, 1}, Values: []float32{0.3, 0.8}, Stride: 1,
			}},
			Pointers: []gltf.PointerChannel{{
				Pointer: "/materials/0/pbrMetallicRoughness/metallicFactor", Interpolation: gltf.InterpolationLinear,
				Times: []float32{0, 1}, Values: []float32{0.4, 0.9}, Stride: 1,
			}},
		}},
	}
	clip, err := anim3d.ClipFromGLTF(doc, 0)
	if err != nil {
		t.Fatalf("ClipFromGLTF: %v", err)
	}
	// Reference clip omits both the morph and pointer channels; MakeClipAdditive must use rest (0.3, 0.4)
	// AND preserve those rest values on the returned additive clip so ApplyAdditivePose onto an empty base
	// initializes from rest before adding the delta (+0.5 -> 0.8 and 0.9).
	emptyRef := &anim3d.Clip{Name: "EmptyRef", Duration: time.Second, JointCount: 1}
	addClip, err := anim3d.MakeClipAdditive(clip, 0, emptyRef)
	if err != nil {
		t.Fatalf("MakeClipAdditive: %v", err)
	}
	composed := anim3d.ApplyAdditivePose(anim3d.Pose{}, addClip.Sample(time.Second), 1, nil)
	if got := composed.Morphs[0].Weights[0]; !(math.Abs(float64(got-0.8)) <= 1e-4) {
		t.Fatalf("composed morph = %v, want 0.8 (rest 0.3 + delta 0.5)", got)
	}
	if got := composed.Pointers["/materials/0/pbrMetallicRoughness/metallicFactor"].Values[0]; !(math.Abs(float64(got-0.9)) <= 1e-4) {
		t.Fatalf("composed metallicFactor = %v, want 0.9 (rest 0.4 + delta 0.5)", got)
	}
}

func TestCollectClipEventsWithModeNonFiniteGuards(t *testing.T) {
	evs := []anim3d.ClipEvent{{Time: 0.5, Name: "hit"}}
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	nan := float32(math.NaN())
	for _, mode := range []anim3d.LoopMode{anim3d.LoopOnce, anim3d.LoopRepeat, anim3d.LoopPingPong} {
		for _, tc := range [][3]float32{
			{0, inf, 1},
			{ninf, 1, 1},
			{0, 1, inf},
			{nan, 1, 1},
			{0, nan, 1},
			{0, 1, nan},
		} {
			if got := anim3d.CollectClipEventsWithMode(evs, tc[0], tc[1], tc[2], mode); len(got) != 0 {
				t.Fatalf("mode=%v args=%v: got %v, want nil", mode, tc, got)
			}
		}
	}
}

func TestEffectiveLoopModeInRootMotionRetargetAndNodes(t *testing.T) {
	// Clip with LoopMode: LoopRepeat and Loop: false must still wrap in ExtractRootMotion, TimeSeek, AddNode, and preserve LoopMode in Retarget.
	clip := &anim3d.Clip{
		Name:       "Walk",
		Duration:   time.Second,
		Loop:       false,
		LoopMode:   anim3d.LoopRepeat,
		JointCount: 1,
		Tracks: []anim3d.JointTrack{{
			JointIndex: 0,
			Translations: []anim3d.Vec3Keyframe{
				{Time: 0, Value: math3d.Vec3{X: 0}},
				{Time: time.Second, Value: math3d.Vec3{X: 10}},
			},
			Rotations: []anim3d.QuatKeyframe{{Time: 0, Value: math3d.QuatIdentity()}},
			Scales:    []anim3d.Vec3Keyframe{{Time: 0, Value: math3d.Vec3One()}},
		}},
	}

	rm := anim3d.ExtractRootMotion(clip, 800*time.Millisecond, 1200*time.Millisecond, anim3d.RootMotionOptions{RootJoint: 0})
	if !(math.Abs(float64(rm.DeltaPos.X-4)) <= 1e-3) {
		t.Fatalf("ExtractRootMotion(LoopMode=LoopRepeat, Loop=false) DeltaPos.X = %v, want 4", rm.DeltaPos.X)
	}

	ts := anim3d.NewTimeSeek(clip)
	if p := ts.Update(1250 * time.Millisecond); !(math.Abs(float64(p.Joints[0].Pos.X-2.5)) <= 1e-2) {
		t.Fatalf("TimeSeek(LoopMode=LoopRepeat) X = %v, want 2.5", p.Joints[0].Pos.X)
	}

	add := &anim3d.AddNode{Clip: clip, Amount: 1}
	if p := add.Update(1250 * time.Millisecond); !(math.Abs(float64(p.Joints[0].Pos.X-2.5)) <= 1e-2) {
		t.Fatalf("AddNode(LoopMode=LoopRepeat) X = %v, want 2.5", p.Joints[0].Pos.X)
	}

	rig, err := anim3d.NewRigFromBones([]anim3d.BoneDesc{{Name: "Hips", Parent: -1, Rest: math3d.TransformIdentity()}})
	if err != nil {
		t.Fatalf("NewRigFromBones: %v", err)
	}
	bm := &anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "humanoid", Bones: map[string]string{"Hips": "Hips"}}
	rt, err := anim3d.Retarget(clip, rig, rig, bm, bm, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatalf("Retarget: %v", err)
	}
	if rt.LoopMode != anim3d.LoopRepeat {
		t.Fatalf("Retarget LoopMode = %v, want LoopRepeat", rt.LoopMode)
	}
}

func TestClipFromGLTFNodePointersDriveJointsAndMorphs(t *testing.T) {
	doc := makePointerTestDoc()
	doc.Nodes = append(doc.Nodes, gltf.Node{Name: "Face", Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Weights: []float32{0, 0}})
	doc.Animations[0].Channels = append(doc.Animations[0].Channels, gltf.AnimationChannel{
		// An ordinary channel on the same node and path loses to the pointer channel, as in Player.
		TargetNode:    0,
		Path:          gltf.PathRotation,
		Interpolation: gltf.InterpolationLinear,
		Times:         []float32{0, 2},
		Values:        []float32{0, 0, 0, 1, 0, 0, 0, 1},
		Stride:        4,
	})
	doc.Animations[0].Pointers = append(doc.Animations[0].Pointers,
		gltf.PointerChannel{
			Pointer:       "/nodes/1/translation",
			Interpolation: gltf.InterpolationLinear,
			Times:         []float32{0, 2},
			Values:        []float32{0, 0, 0, 4, 0, 0},
			Stride:        3,
		},
		gltf.PointerChannel{
			Pointer:       "/nodes/1/weights",
			Interpolation: gltf.InterpolationLinear,
			Times:         []float32{0, 2},
			Values:        []float32{0, 0, 1, 0.5},
			Stride:        2,
		},
	)

	clip, err := anim3d.ClipFromGLTF(doc, 0)
	if err != nil {
		t.Fatalf("ClipFromGLTF: %v", err)
	}
	pose := clip.Sample(time.Second)

	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	if err := player.PlayByName("Glow"); err != nil {
		t.Fatalf("PlayByName(Glow): %v", err)
	}
	player.Seek(time.Second)

	wantQ := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/4)
	if !pose.Joints[0].Rot.ApproxEqual(wantQ, 1e-5) {
		t.Fatalf("clip joint 0 rot @1s = %v, want %v", pose.Joints[0].Rot, wantQ)
	}
	if !player.LocalTransform(0).Rot.ApproxEqual(pose.Joints[0].Rot, 1e-5) {
		t.Fatalf("player joint 0 rot %v != clip joint 0 rot %v", player.LocalTransform(0).Rot, pose.Joints[0].Rot)
	}
	if got := pose.Joints[1].Pos; !approxF32(got.X, 2, 1e-5) {
		t.Fatalf("clip joint 1 pos @1s = %v, want X 2", got)
	}
	if !player.LocalTransform(1).Pos.ApproxEqual(pose.Joints[1].Pos, 1e-5) {
		t.Fatalf("player joint 1 pos %v != clip joint 1 pos %v", player.LocalTransform(1).Pos, pose.Joints[1].Pos)
	}
	if got := pose.Morphs[1].Weights; !approxSlice32(got, []float32{0.5, 0.25}, 1e-5) {
		t.Fatalf("clip node 1 morph weights @1s = %v, want [0.5 0.25]", got)
	}
	if _, ok := pose.Pointers["/nodes/0/rotation"]; !ok {
		t.Fatalf("clip pose lost the /nodes/0/rotation pointer: %v", pose.Pointers)
	}
}
