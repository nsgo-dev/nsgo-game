package sound_test

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)

type boxWall struct {
	min, max sound.Vec3
	mat      sound.AcousticMaterial
}

type boxWorldOccluder struct {
	walls []boxWall
}

func (o *boxWorldOccluder) addBox(center, half sound.Vec3, mat sound.AcousticMaterial) {
	o.walls = append(o.walls, boxWall{
		min: sound.V3(center.X-half.X, center.Y-half.Y, center.Z-half.Z),
		max: sound.V3(center.X+half.X, center.Y+half.Y, center.Z+half.Z),
		mat: mat,
	})
}

func intersectSegmentAABB(from, to, bMin, bMax sound.Vec3) (tEnter, tExit float64, ok bool) {
	dx := float64(to.X - from.X)
	dy := float64(to.Y - from.Y)
	dz := float64(to.Z - from.Z)
	tMin, tMax := 0.0, 1.0
	slab := func(o, d, lo, hi float64) bool {
		if math.Abs(d) < 1e-12 {
			return o >= lo && o <= hi
		}
		t1 := (lo - o) / d
		t2 := (hi - o) / d
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 > tMin {
			tMin = t1
		}
		if t2 < tMax {
			tMax = t2
		}
		return tMin <= tMax
	}
	if !slab(float64(from.X), dx, float64(bMin.X), float64(bMax.X)) ||
		!slab(float64(from.Y), dy, float64(bMin.Y), float64(bMax.Y)) ||
		!slab(float64(from.Z), dz, float64(bMin.Z), float64(bMax.Z)) {
		return 0, 0, false
	}
	return tMin, tMax, true
}

func (o *boxWorldOccluder) TraceOcclusion(from, to sound.Vec3) sound.OcclusionHit {
	dx := float64(to.X - from.X)
	dy := float64(to.Y - from.Y)
	dz := float64(to.Z - from.Z)
	segLen := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if math.IsNaN(segLen) || math.IsInf(segLen, 0) || segLen <= 1e-6 {
		return sound.OcclusionHit{HitFraction: 1}
	}
	var (
		hitCount       int
		firstT         = 2.0
		totalThickness float64
		combinedTrans  = 1.0
		minLP          float32
		firstMat       sound.AcousticMaterial
	)
	for _, w := range o.walls {
		t0, t1, ok := intersectSegmentAABB(from, to, w.min, w.max)
		if !ok {
			continue
		}
		hitCount++
		totalThickness += (t1 - t0) * segLen
		combinedTrans *= float64(w.mat.Transmission)
		if w.mat.LowPassHz > 0 && (minLP == 0 || w.mat.LowPassHz < minLP) {
			minLP = w.mat.LowPassHz
		}
		if t0 < firstT {
			firstT = t0
			firstMat = w.mat
		}
	}
	if hitCount == 0 {
		return sound.OcclusionHit{HitFraction: 1}
	}
	effMat := firstMat
	if hitCount > 1 {
		if combinedTrans > 0 {
			effMat.Transmission = float32(math.Pow(combinedTrans, 1.0/float64(hitCount)))
		} else {
			effMat.Transmission = 0
		}
		effMat.LowPassHz = minLP
	}
	return sound.OcclusionHit{
		Hit:         true,
		HitFraction: float32(firstT),
		Distance:    float32(firstT * segLen),
		Point:       sound.V3(from.X+float32(dx*firstT), from.Y+float32(dy*firstT), from.Z+float32(dz*firstT)),
		WallCount:   hitCount,
		Thickness:   float32(totalThickness),
		Material:    effMat,
	}
}

func TestPlayback3DWallOcclusionSmoothWithoutZipperClicks(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})

	occ := &boxWorldOccluder{}
	eng := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder:   occ,
		SmoothTime: 60 * time.Millisecond,
	})
	mixer.SetAcoustics(eng)

	listener := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      50,
	}
	mixer.SetListener3D(listener)

	toneFX := mixer.PCMEffect(makeSinePCM(4000, 0.7, 4096, sr, 1), "sfx", 4)
	pb := toneFX.Play3D(sound.V3(0, 0, -8), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	if !pb.Playing() {
		t.Fatal("Playback3D did not start")
	}

	// Phase 1: clear line of sight -> full direct gain and bypassed cutoff.
	mixer.StepAcoustics(16 * time.Millisecond)
	if pb.Occlusion() != 0 || pb.CutoffHz() != 0 {
		t.Fatalf("clear path: occlusion=%v cutoff=%v, want 0 and 0", pb.Occlusion(), pb.CutoffHz())
	}
	openGain := pb.Gain()
	openBuf := renderBlocks(out, 8, 256, 2)
	openRMS := rmsFloat32(openBuf[len(openBuf)/2:])

	// Phase 2: insert a solid concrete wall between listener and source -> gain & CutoffHz glide smoothly.
	occ.addBox(sound.V3(0, 0, -4), sound.V3(5, 4, 0.25), sound.AcousticMaterialConcrete)

	prevGain := pb.Gain()
	var prevL, prevR float32
	if len(openBuf) >= 2 {
		prevL, prevR = openBuf[len(openBuf)-2], openBuf[len(openBuf)-1]
	}
	maxStepJump := float32(0)
	blockBuf := make([]float32, 256*2)
	for step := range 25 {
		mixer.StepAcoustics(16 * time.Millisecond)
		g := pb.Gain()
		if step == 1 {
			if !(g < openGain && g > openGain*sound.AcousticMaterialConcrete.Transmission*1.5) {
				t.Fatalf("expected smooth intermediate gain after 1 step, got %v (open=%v)", g, openGain)
			}
		}
		if !(g <= prevGain+1e-4) {
			t.Fatalf("gain increased unexpectedly during occlusion step %d: %v -> %v", step, prevGain, g)
		}
		prevGain = g

		clear(blockBuf)
		out.render(blockBuf)
		for f := 0; f < len(blockBuf); f += 2 {
			dL := float32(math.Abs(float64(blockBuf[f] - prevL)))
			dR := float32(math.Abs(float64(blockBuf[f+1] - prevR)))
			maxStepJump = max(maxStepJump, dL, dR)
			prevL, prevR = blockBuf[f], blockBuf[f+1]
		}
	}
	wantGain := openGain * sound.AcousticMaterialConcrete.Transmission
	if !(math.Abs(float64(pb.Gain()-wantGain)) <= 0.02) {
		t.Fatalf("occluded Gain = %v, want ~%v", pb.Gain(), wantGain)
	}
	if !(pb.CutoffHz() > 400 && pb.CutoffHz() < 650) {
		t.Fatalf("occluded CutoffHz = %v, want ~500 Hz", pb.CutoffHz())
	}
	// Negated so a NaN, which max propagates, fails the check instead of passing it.
	if !(maxStepJump <= 0.45) {
		t.Fatalf("detected potential zipper discontinuity during occlusion transition: max sample delta = %v", maxStepJump)
	}
	occludedBuf := renderBlocks(out, 8, 256, 2)
	occludedRMS := rmsFloat32(occludedBuf[len(occludedBuf)/2:])
	gainOnlyRMS := openRMS * float64(sound.AcousticMaterialConcrete.Transmission)
	if !(occludedRMS < gainOnlyRMS*0.25) {
		t.Fatalf("occluded 4 kHz RMS = %v not low-pass muffled below gain-only %v", occludedRMS, gainOnlyRMS)
	}
}

func TestObstructionPreservesWetReverbSend(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})

	hall := sound.Zone{
		Name:       "hall",
		Shape:      sound.BoxZone{Min: sound.V3(-20, -5, -20), Max: sound.V3(20, 5, 20)},
		Bus:        "hall",
		ReverbSend: 0.7,
	}
	mixer.SetZones("outdoor", hall)
	mixer.SetGroupEffects("reverb", sound.Reverb(0.75, 0.25, 1.0))
	mixer.SetBusSend("sfx", "reverb", 0.7)

	occ := &boxWorldOccluder{}
	occ.addBox(sound.V3(0, 0, -4), sound.V3(2, 3, 0.25), sound.AcousticMaterialConcrete)
	eng := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder:   occ,
		SmoothTime: -1,
	})
	mixer.SetAcoustics(eng)
	listener := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      40,
	}
	mixer.SetListener3D(listener)
	mixer.StepZones3D(listener.Position, 100*time.Millisecond)

	impFX := mixer.PCMEffect(makeImpulsePCM(0.9, 64, sr, 2), "sfx", 4)
	pb := impFX.Play3D(sound.V3(0, 0, -8), audio.Voice{Volume: 1}, sound.Spatial3DOptions{})
	if !pb.Playing() {
		t.Fatal("obstructed Playback3D did not start")
	}
	mixer.StepAcoustics(16 * time.Millisecond)

	if !(pb.Obstruction() > 0.8 && pb.Occlusion() == 0) {
		t.Fatalf("same-room pillar: obstruction=%v occlusion=%v, want obstruction>0.8 occlusion=0", pb.Obstruction(), pb.Occlusion())
	}
	if !(pb.WetSendGain() > 0.95) {
		t.Fatalf("obstructed WetSendGain = %v, want preserved ~1.0", pb.WetSendGain())
	}
	if !(pb.AcousticState().DirectGain < 0.15) {
		t.Fatalf("obstructed DirectGain = %v, want attenuated < 0.15", pb.AcousticState().DirectGain)
	}

	renderBlocks(out, 2, 256, 2)
	tail := renderBlocks(out, 16, 256, 2)
	tailRMS := rmsFloat32(tail)
	if !(tailRMS > 2e-3) {
		t.Fatalf("obstructed same-room reverb tail RMS = %v, want preserved audible reverb > 2e-3", tailRMS)
	}
}

func TestMultiRaySoftEdgeAndRaycastBudgetCadence(t *testing.T) {
	occ := &boxWorldOccluder{}
	occ.addBox(sound.V3(-5, 0, -4), sound.V3(5, 4, 0.2), sound.AcousticMaterialConcrete)

	eng := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder:     occ,
		SampleRays:   5,
		SourceRadius: 0.6,
		SmoothTime:   -1,
	})
	listener := sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0)}

	edge := eng.Evaluate(listener, sound.V3(0, 0, -8), sound.Spatial3DOptions{})
	deep := eng.Evaluate(listener, sound.V3(-3, 0, -8), sound.Spatial3DOptions{})
	open := eng.Evaluate(listener, sound.V3(3, 0, -8), sound.Spatial3DOptions{})
	if !(deep.DirectGain < edge.DirectGain && edge.DirectGain < open.DirectGain) {
		t.Fatalf("expected soft-edge gradient deep(%v) < edge(%v) < open(%v)", deep.DirectGain, edge.DirectGain, open.DirectGain)
	}
	if !(edge.Obstruction > 0 && edge.WetSendGain == 1) {
		t.Fatalf("partial multi-ray edge should classify as obstruction with WetSendGain=1, got %+v", edge)
	}

	_, mixer, _ := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: 8000, Channels: 2})
	countingOcc := &countingOccluder{inner: occ}
	budgetEng := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder:       countingOcc,
		UpdateInterval: 50 * time.Millisecond,
		RaycastBudget:  2,
		SampleRays:     1,
		SmoothTime:     -1,
	})
	mixer.SetAcoustics(budgetEng)
	mixer.SetListener3D(listener)

	fx := mixer.PCMEffect(makeSinePCM(440, 0.5, 8000, 8000, 1), "sfx", 8)
	var pbs [4]*sound.Playback3D
	for i := range pbs {
		pbs[i] = fx.Play3D(sound.V3(3, 0, -8), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	}
	countingOcc.count = 0
	for i := range pbs {
		pbs[i].SetPosition(sound.V3(-3, 0, -8))
	}

	mixer.StepAcoustics(10 * time.Millisecond)
	if budgetEng.LastRaycastCount() != 0 || countingOcc.count != 0 {
		t.Fatalf("cadence step below UpdateInterval traced %d rays, want 0", countingOcc.count)
	}

	mixer.StepAcoustics(50 * time.Millisecond)
	if budgetEng.LastRaycastCount() != 2 || countingOcc.count != 2 {
		t.Fatalf("budgeted step traced %d rays (last=%d), want 2", countingOcc.count, budgetEng.LastRaycastCount())
	}
	occludedAfterStep1 := 0
	for _, pb := range pbs {
		if pb.Occlusion() > 0.5 {
			occludedAfterStep1++
		}
	}
	if occludedAfterStep1 != 2 {
		t.Fatalf("expected 2 occluded voices after budget step 1, got %d", occludedAfterStep1)
	}

	mixer.StepAcoustics(16 * time.Millisecond)
	if budgetEng.LastRaycastCount() != 2 || countingOcc.count != 4 {
		t.Fatalf("second budgeted step traced total %d rays (last=%d), want 4 (last 2)", countingOcc.count, budgetEng.LastRaycastCount())
	}
	occludedAfterStep2 := 0
	for _, pb := range pbs {
		if pb.Occlusion() > 0.5 {
			occludedAfterStep2++
		}
	}
	if occludedAfterStep2 != 4 {
		t.Fatalf("expected all 4 voices updated after round-robin step 2, got %d", occludedAfterStep2)
	}
}

type countingOccluder struct {
	inner sound.AcousticOccluder
	count int
}

func (c *countingOccluder) TraceOcclusion(from, to sound.Vec3) sound.OcclusionHit {
	c.count++
	return c.inner.TraceOcclusion(from, to)
}

func TestAcousticPortalRoutingPanShiftOpennessAndClosing(t *testing.T) {
	const sr = 48000
	_, mixer, _ := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: sr, Channels: 2})

	occ := &boxWorldOccluder{}
	occ.addBox(sound.V3(0, 0, -5), sound.V3(12, 4, 0.25), sound.AcousticMaterialConcrete)

	roomA := sound.Zone{Name: "roomA", Shape: sound.BoxZone{Min: sound.V3(-12, -4, -5), Max: sound.V3(12, 4, 5)}, Bus: "roomA"}
	roomB := sound.Zone{Name: "roomB", Shape: sound.BoxZone{Min: sound.V3(-12, -4, -15), Max: sound.V3(12, 4, -5)}, Bus: "roomB"}
	mixer.SetZones("outdoor", roomA, roomB)

	eng := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder:   occ,
		SmoothTime: 40 * time.Millisecond,
	})
	eng.AddPortal(sound.AcousticPortal{
		ID:       "door_right",
		ZoneA:    "roomA",
		ZoneB:    "roomB",
		Position: sound.V3(4, 0, -5),
		Normal:   sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Width:    2,
		Height:   3,
		Openness: 0,
	})
	mixer.SetAcoustics(eng)

	listener := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      60,
	}
	mixer.SetListener3D(listener)

	fx := mixer.PCMEffect(makeSinePCM(1000, 0.7, 4096, sr, 1), "sfx", 4)
	pb := fx.Play3D(sound.V3(-4, 0, -8), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	if !pb.Playing() {
		t.Fatal("behind-wall Playback3D did not start")
	}

	stepMany := func() {
		for range 25 {
			mixer.StepAcoustics(20 * time.Millisecond)
		}
	}

	// 1. Door closed: full concrete occlusion, pan stays negative (left toward emitter).
	stepMany()
	closedGain := pb.AcousticState().DirectGain
	closedPan := pb.Pan()
	closedCutoff := pb.CutoffHz()
	if pb.AcousticState().ViaPortal {
		t.Fatal("expected ViaPortal=false when door is closed")
	}
	if !(closedPan < -0.3) {
		t.Fatalf("closed door pan = %v, want < -0.3", closedPan)
	}
	if !(closedGain < 0.12 && closedCutoff > 400 && closedCutoff < 650) {
		t.Fatalf("closed door occlusion unexpected: gain=%v cutoff=%v", closedGain, closedCutoff)
	}

	// 2. Half-open door: apparent pan shifts right toward doorway and transmission increases!
	if !eng.SetPortalOpenness("door_right", 0.5) {
		t.Fatal("SetPortalOpenness returned false")
	}
	stepMany()
	halfGain := pb.AcousticState().DirectGain
	halfPan := pb.Pan()
	if !pb.AcousticState().ViaPortal {
		t.Fatal("expected ViaPortal=true when door is half open")
	}
	if !(halfPan > 0.1) {
		t.Fatalf("half-open doorway pan = %v, want shifted right > 0.1", halfPan)
	}
	if !(halfGain > closedGain*3) {
		t.Fatalf("half-open DirectGain = %v, want >> closedGain %v", halfGain, closedGain)
	}

	// 3. Fully open door: higher transmission and stronger pull toward doorway.
	eng.SetPortalOpenness("door_right", 1.0)
	stepMany()
	openGain := pb.AcousticState().DirectGain
	openPan := pb.Pan()
	openCutoff := pb.CutoffHz()
	if !(openGain > halfGain*1.2) {
		t.Fatalf("fully open DirectGain = %v, want > halfGain %v", openGain, halfGain)
	}
	if !(openPan > halfPan) {
		t.Fatalf("fully open pan = %v, want > halfPan %v", openPan, halfPan)
	}
	if openCutoff != 0 && !(openCutoff > closedCutoff*4) {
		t.Fatalf("fully open CutoffHz = %v, want bright compared to closed %v", openCutoff, closedCutoff)
	}

	// 4. Close door again: restores full wall occlusion and left pan!
	eng.SetPortalOpenness("door_right", 0)
	stepMany()
	if pb.AcousticState().ViaPortal {
		t.Fatal("expected ViaPortal=false after re-closing door")
	}
	if !(math.Abs(float64(pb.AcousticState().DirectGain-closedGain)) <= 0.02) {
		t.Fatalf("re-closed DirectGain = %v, want ~%v", pb.AcousticState().DirectGain, closedGain)
	}
	if !(math.Abs(float64(pb.Pan()-closedPan)) <= 0.05) {
		t.Fatalf("re-closed Pan = %v, want ~%v", pb.Pan(), closedPan)
	}

	// 5. Multi-room shortest open portal path: roomA -> roomB -> roomC.
	roomC := sound.Zone{Name: "roomC", Shape: sound.BoxZone{Min: sound.V3(-12, -4, -25), Max: sound.V3(12, 4, -15)}, Bus: "roomC"}
	mixer.SetZones("outdoor", roomA, roomB, roomC)
	eng.SetPortalOpenness("door_right", 1.0)
	eng.AddPortal(sound.AcousticPortal{
		ID:       "door_bc",
		ZoneA:    "roomB",
		ZoneB:    "roomC",
		Position: sound.V3(4, 0, -15),
		Normal:   sound.V3(0, 0, -1),
		Width:    2,
		Height:   3,
		Openness: 0.8,
	})
	stMulti := eng.Evaluate(listener, sound.V3(-2, 0, -20), sound.Spatial3DOptions{})
	if !stMulti.ViaPortal || !(math.Abs(float64(stMulti.PortalOpenness-0.8)) <= 0.02) {
		t.Fatalf("multi-room portal path = %+v, want ViaPortal=true PortalOpenness~0.8", stMulti)
	}
	if !(stMulti.ApparentPosition.X > 1.0) {
		t.Fatalf("multi-room apparent position = %+v, want pulled right toward roomA doorway", stMulti.ApparentPosition)
	}
}

func TestEarlyReflectionsDistanceAbsorptionImpulseAndZeroAllocs(t *testing.T) {
	const sr = 48000
	listener := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
	}

	smallRoom := sound.BoxZone{Min: sound.V3(-3.43, -2.5, -4.0), Max: sound.V3(3.43, 2.5, 4.0)}
	largeRoom := sound.BoxZone{Min: sound.V3(-7.0, -4.0, -7.0), Max: sound.V3(7.0, 4.0, 7.0)}

	tapsReflective := sound.ComputeShoeboxEarlyReflections(smallRoom, listener, listener.Position, 0.10, sound.DefaultSpeedOfSound)
	tapsAbsorbent := sound.ComputeShoeboxEarlyReflections(smallRoom, listener, listener.Position, 0.75, sound.DefaultSpeedOfSound)
	tapsLarge := sound.ComputeShoeboxEarlyReflections(largeRoom, listener, listener.Position, 0.10, sound.DefaultSpeedOfSound)

	if len(tapsReflective) != 6 || len(tapsAbsorbent) != 6 || len(tapsLarge) != 6 {
		t.Fatalf("shoebox tap counts = %d, %d, %d, want 6 each", len(tapsReflective), len(tapsAbsorbent), len(tapsLarge))
	}
	for i, tap := range tapsReflective {
		if tap.Delay < 5*time.Millisecond || tap.Delay > 50*time.Millisecond {
			t.Fatalf("tap %d delay = %v outside [5ms, 50ms]", i, tap.Delay)
		}
		if !(tap.Gain > tapsAbsorbent[i].Gain*2.5) {
			t.Fatalf("tap %d reflective gain %v not much higher than absorbent %v", i, tap.Gain, tapsAbsorbent[i].Gain)
		}
		if !(tapsLarge[i].Delay > tap.Delay) {
			t.Fatalf("tap %d large room delay %v not greater than small room %v", i, tapsLarge[i].Delay, tap.Delay)
		}
	}

	// Ray-driven early reflections: 4 walls around listener at 3.43m -> ~20ms delay.
	occ := &boxWorldOccluder{}
	occ.addBox(sound.V3(-3.43-0.25, 0, 0), sound.V3(0.25, 4, 8), sound.AcousticMaterialConcrete)
	occ.addBox(sound.V3(3.43+0.25, 0, 0), sound.V3(0.25, 4, 8), sound.AcousticMaterialConcrete)
	occ.addBox(sound.V3(0, 0, -5.145-0.25), sound.V3(8, 4, 0.25), sound.AcousticMaterialConcrete)
	occ.addBox(sound.V3(0, 0, 5.145+0.25), sound.V3(8, 4, 0.25), sound.AcousticMaterialConcrete)
	rayTaps := sound.ComputeRayEarlyReflections(occ, listener, 12, 0.25, sound.DefaultSpeedOfSound, 6)
	if len(rayTaps) < 4 || len(rayTaps) > 6 {
		t.Fatalf("rayTaps len = %d, want in [4, 6]", len(rayTaps))
	}
	if !(math.Abs(rayTaps[0].Delay.Seconds()-0.020) <= 0.002) {
		t.Fatalf("closest ray reflection delay = %v, want ~20ms", rayTaps[0].Delay)
	}

	// EarlyReflectionBank produces measurable impulse reflections at expected 5-50 ms sample offsets.
	bank := sound.NewEarlyReflectionBank(sr, 2)
	testTaps := []sound.EarlyReflectionTap{
		{Delay: 10 * time.Millisecond, Gain: 0.4, Pan: -0.8, CutoffHz: 8000},
		{Delay: 25 * time.Millisecond, Gain: 0.3, Pan: 0.8, CutoffHz: 6000},
		{Delay: 40 * time.Millisecond, Gain: 0.2, Pan: 0, CutoffHz: 4000},
	}
	bank.Configure(1.0, testTaps)

	frames := int(0.050 * sr)
	buf := make([]float32, frames*2)
	buf[0], buf[1] = 1.0, 1.0
	bank.Process(buf)

	energyAround := func(ms float64) (lPeak, rPeak float32) {
		center := int(math.Round(ms * 0.001 * sr))
		for f := max(0, center-4); f <= min(frames-1, center+4); f++ {
			lPeak = max(lPeak, float32(math.Abs(float64(buf[f*2]))))
			rPeak = max(rPeak, float32(math.Abs(float64(buf[f*2+1]))))
		}
		return lPeak, rPeak
	}
	l10, r10 := energyAround(10)
	if !(l10 > 0.1 && l10 > r10*2) {
		t.Fatalf("10ms left-panned reflection: L=%v R=%v, want L>0.1 and L>2*R", l10, r10)
	}
	l25, r25 := energyAround(25)
	if !(r25 > 0.05 && r25 > l25*2) {
		t.Fatalf("25ms right-panned reflection: L=%v R=%v, want R>0.05 and R>2*L", l25, r25)
	}
	l40, r40 := energyAround(40)
	if !(l40 > 0.03 && math.Abs(float64(l40-r40)) < 1e-4) {
		t.Fatalf("40ms centered reflection: L=%v R=%v", l40, r40)
	}
	l5, r5 := energyAround(5)
	if !(l5 <= 1e-6) || !(r5 <= 1e-6) {
		t.Fatalf("unexpected energy at 5ms before first tap: L=%v R=%v", l5, r5)
	}

	// Zero heap allocations per block on EarlyReflectionBank.Process and ProcessWetAdd.
	block := make([]float32, 256*2)
	outBlock := make([]float32, 256*2)
	for i := range block {
		block[i] = 0.25
	}
	bank.Process(block)
	if allocs := testing.AllocsPerRun(100, func() {
		bank.Process(block)
	}); allocs != 0 {
		t.Fatalf("EarlyReflectionBank.Process allocated %v times/run, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		clear(outBlock)
		bank.ProcessWetAdd(outBlock, block)
	}); allocs != 0 {
		t.Fatalf("EarlyReflectionBank.ProcessWetAdd allocated %v times/run, want 0", allocs)
	}

	// Lock-free concurrent updates + audio rendering under -race.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 200 {
			bank.Configure(float32(i%5+1)*0.2, testTaps)
			bank.SetMono(i%2 == 0)
		}
	}()
	go func() {
		defer wg.Done()
		tmp := make([]float32, 256*2)
		for range 200 {
			tmp[0], tmp[1] = 0.5, 0.5
			bank.Process(tmp)
			for _, s := range tmp {
				if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
					t.Errorf("non-finite sample from EarlyReflectionBank: %v", s)
					return
				}
			}
		}
	}()
	wg.Wait()

	// NaN / Inf sanitization on taps and wet gain.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	bank.Configure(nan, []sound.EarlyReflectionTap{{Delay: 10 * time.Millisecond, Gain: nan, Pan: inf, CutoffHz: nan}})
	bank.Process(block)
	for _, s := range block {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("NaN/Inf tap polluted output: %v", s)
		}
	}

	fxER := sound.EarlyReflections(0.5, testTaps...)
	offline := make([]float64, frames*2)
	offline[0], offline[1] = 1.0, 1.0
	fxER.ProcessSamples(offline, sr, 2)
	if !(math.Abs(offline[int(0.010*sr)*2]) >= 0.05) {
		t.Fatalf("offline EarlyReflections produced no 10ms reflection: %v", offline[int(0.010*sr)*2])
	}
	if err := sound.ValidateEffectName("earlyReflections"); err == nil {
		t.Fatal("expected earlyReflections to be reserved as built-in effect name")
	}

	_, mixer, rtOut := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: sr, Channels: 2})
	mixer.SetEarlyReflections(0.4, testTaps...)
	toneFX := mixer.PCMEffect(makeSinePCM(880, 0.5, 4096, sr, 2), "sfx", 4)
	toneFX.Play3D(sound.V3(2, 0, -4), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	rtBuf := make([]float32, 256*2)
	rtOut.render(rtBuf)
	if allocs := testing.AllocsPerRun(50, func() {
		rtOut.render(rtBuf)
	}); allocs != 0 {
		t.Fatalf("Mixer.RenderSoftware with live EarlyReflectionBank allocated %v times/run, want 0", allocs)
	}
}

func TestWetSendSyncOnPauseMuteAndBusSendChanges(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: sr, Channels: 2})
	// Use a zero-latency pass-through effect on the reverb send bus so any wet-send leak is
	// immediately visible on the very next rendered audio block without a multi-second tail.
	mixer.SetGroupEffects("reverb", sound.Gain(1.0))
	mixer.SetBusSend("sfx", "reverb", 0.8)

	occ := &boxWorldOccluder{}
	// Opaque same-room pillar: DirectGain == 0 (silent dry path) while WetSendGain == 1,
	// so every non-zero output sample comes strictly from the pre-occlusion wet reverb send.
	opaqueMat := sound.AcousticMaterial{Transmission: 0, LowPassHz: 400, Absorption: 0.9}
	occ.addBox(sound.V3(0, 0, -4), sound.V3(2, 3, 0.25), opaqueMat)
	sameRoom := sound.Zone{Name: "hall", Shape: sound.BoxZone{Min: sound.V3(-20, -5, -20), Max: sound.V3(20, 5, 20)}, Bus: "hall"}
	mixer.SetZones("outdoor", sameRoom)
	eng := sound.NewAcousticEngine(sound.AcousticConfig{Occluder: occ, SmoothTime: -1})
	mixer.SetAcoustics(eng)
	mixer.SetListener3D(sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0), Near: 1, Far: 40})

	fx := mixer.PCMEffect(makeSinePCM(1000, 0.8, 4096, sr, 1), "sfx", 4)
	pb := fx.Play3D(sound.V3(0, 0, -8), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	if !pb.Playing() {
		t.Fatal("obstructed Playback3D did not start")
	}
	mixer.StepAcoustics(16 * time.Millisecond)

	// Confirm wet send is audible initially.
	if rms := rmsFloat32(renderBlocks(out, 4, 256, 2)); !(rms > 0.05) {
		t.Fatalf("initial obstructed wet send RMS = %v, want > 0.05", rms)
	}

	// 1. SetPaused(true) must immediately silence wet send (no full-volume reverb leak).
	mixer.SetPaused(true)
	if rms := rmsFloat32(renderBlocks(out, 4, 256, 2)); !(rms <= 1e-6) {
		t.Fatalf("SetPaused(true) leaked wet reverb audio: RMS = %v, want 0", rms)
	}
	mixer.SetPaused(false)
	if rms := rmsFloat32(renderBlocks(out, 4, 256, 2)); !(rms > 0.05) {
		t.Fatalf("after unpausing, wet send RMS = %v, want > 0.05", rms)
	}

	// 2. SetMaster(0) must immediately silence wet send.
	mixer.SetMaster(0)
	if rms := rmsFloat32(renderBlocks(out, 4, 256, 2)); !(rms <= 1e-6) {
		t.Fatalf("SetMaster(0) leaked wet reverb audio: RMS = %v, want 0", rms)
	}
	mixer.SetMaster(1)
	if rms := rmsFloat32(renderBlocks(out, 4, 256, 2)); !(rms > 0.05) {
		t.Fatalf("after restoring master, wet send RMS = %v, want > 0.05", rms)
	}

	// 3. SetVolume("sfx", 0) must immediately silence wet send.
	mixer.SetVolume("sfx", 0)
	if rms := rmsFloat32(renderBlocks(out, 4, 256, 2)); !(rms <= 1e-6) {
		t.Fatalf("SetVolume(sfx, 0) leaked wet reverb audio: RMS = %v, want 0", rms)
	}
	mixer.SetVolume("sfx", 1)
	if rms := rmsFloat32(renderBlocks(out, 4, 256, 2)); !(rms > 0.05) {
		t.Fatalf("after restoring group volume, wet send RMS = %v, want > 0.05", rms)
	}

	// 4. Clearing bus send via SetBusSend("sfx", "reverb", 0) while still playing must immediately silence wet send.
	mixer.SetBusSend("sfx", "reverb", 0)
	if rms := rmsFloat32(renderBlocks(out, 4, 256, 2)); !(rms <= 1e-6) {
		t.Fatalf("SetBusSend(sfx, reverb, 0) leaked wet reverb audio while playing: RMS = %v, want 0", rms)
	}
	mixer.SetBusSend("sfx", "reverb", 0.8)
	if rms := rmsFloat32(renderBlocks(out, 4, 256, 2)); !(rms > 0.05) {
		t.Fatalf("after restoring bus send, wet send RMS = %v, want > 0.05", rms)
	}
	pb.Stop()
}

func TestEarlyReflectionFadeOutStaleRingAndNaNRecovery(t *testing.T) {
	const sr = 48000
	// 1. Live rtEngine fade-out when disabling early reflections + zero stale old-room replay on re-enable.
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: sr, Channels: 2})
	tap := []sound.EarlyReflectionTap{{Delay: 10 * time.Millisecond, Gain: 0.9, Pan: 0, CutoffHz: 8000}}
	mixer.SetEarlyReflections(0.9, tap...)

	// Feed a steady tone long enough to fill the 10ms delay line.
	dcSamples := make([]float64, 4096)
	for i := range dcSamples {
		dcSamples[i] = 0.5
	}
	fx := mixer.PCMEffect(sound.PCM{Samples: dcSamples, SampleRate: sr, Channels: 1}, "sfx", 2)
	pb := fx.Play3D(sound.V3(0, 0, -2), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	renderBlocks(out, 6, 256, 2) // 32ms rendered; 10ms delay ring is full of 0.5

	// Stop the voice so only the 10ms early reflection tail remains, then disable early reflections.
	pb.Stop()
	mixer.SetEarlyReflections(0)
	// First block after disabling (256 frames ~= 5.3ms, covering the 5ms crossfade-out) must fade out
	// smoothly rather than cutting immediately to 0 on sample 0.
	fadeBlock := renderBlocks(out, 1, 256, 2)
	if !(math.Abs(float64(fadeBlock[0])) >= 0.05) {
		t.Fatalf("expected smooth crossfade-out on disable (first sample should carry fading reflection), got %v", fadeBlock[0])
	}
	// After fade completes (~240 frames at 48kHz), tail samples must be silent.
	if !(math.Abs(float64(fadeBlock[len(fadeBlock)-2])) <= 1e-4) {
		t.Fatalf("expected fade-out to reach silence by end of 5.3ms block, got %v", fadeBlock[len(fadeBlock)-2])
	}

	// Now re-enable early reflections with silence input: stale old-room samples MUST NOT replay!
	mixer.SetEarlyReflections(0.9, tap...)
	reEnabled := renderBlocks(out, 4, 256, 2)
	if rms := rmsFloat32(reEnabled); !(rms <= 1e-6) {
		t.Fatalf("re-enabling early reflections replayed stale old-room samples: RMS = %v, want 0", rms)
	}

	// 2. NaN / Inf input sample sanitization in EarlyReflectionBank (must not poison dst or latch LP filters).
	bank := sound.NewEarlyReflectionBank(sr, 2)
	bank.Configure(0.8, []sound.EarlyReflectionTap{{Delay: 5 * time.Millisecond, Gain: 0.7, Pan: 0.2, CutoffHz: 2500}})
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	badSrc := make([]float32, 256*2)
	badDst := make([]float32, 256*2)
	badSrc[0], badSrc[1] = nan, inf
	badSrc[2], badSrc[3] = ninf, nan
	badSrc[4], badSrc[5] = 0.8, 0.8
	bank.ProcessWetAdd(badDst, badSrc)
	for i, s := range badDst {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("ProcessWetAdd produced non-finite dst[%d] = %v", i, s)
		}
	}

	// Subsequent finite impulse must produce clean finite reflections (LP filter not latched to NaN).
	cleanSrc := make([]float32, 512*2)
	cleanDst := make([]float32, 512*2)
	cleanSrc[0], cleanSrc[1] = 1.0, 1.0
	bank.ProcessWetAdd(cleanDst, cleanSrc)
	peak := float32(0)
	for i, s := range cleanDst {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("LP filter latched non-finite sample at cleanDst[%d] = %v", i, s)
		}
		if a := float32(math.Abs(float64(s))); math.IsNaN(float64(a)) || a > peak {
			peak = a
		}
	}
	if !(peak >= 0.05) {
		t.Fatalf("expected finite reflection recovery after NaN input, got peak %v", peak)
	}

	// 3. EarlyReflections BusEffect with channels > 2 returns safe no-op instance.
	fxER := sound.EarlyReflections(0.5, tap...)
	sbe, ok := fxER.(sound.StatefulBusEffect)
	if !ok {
		t.Fatal("EarlyReflections should implement StatefulBusEffect")
	}
	inst4 := sbe.Instance(sr, 4)
	quad := []float32{0.5, -0.5, 0.25, -0.25, 0.1, 0.2, 0.3, 0.4}
	wantQuad := append([]float32(nil), quad...)
	inst4.Process(quad)
	for i := range quad {
		if quad[i] != wantQuad[i] {
			t.Fatalf("4-channel EarlyReflections instance modified sample[%d]: got %v, want %v", i, quad[i], wantQuad[i])
		}
	}
}

func TestAcousticsNonFiniteInputsGuard(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	occ := &countingOccluder{inner: &boxWorldOccluder{}}
	eng := sound.NewAcousticEngine(sound.AcousticConfig{Occluder: occ, SmoothTime: -1})
	finiteL := sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0)}
	nanL := sound.Listener3D{Position: sound.V3(nan, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0)}

	st1 := eng.Evaluate(nanL, sound.V3(1, 2, -3), sound.Spatial3DOptions{})
	st2 := eng.Evaluate(finiteL, sound.V3(inf, nan, -3), sound.Spatial3DOptions{})
	if occ.count != 0 {
		t.Fatalf("Evaluate with non-finite coordinates called occluder %d times, want 0", occ.count)
	}
	for _, p := range []sound.Vec3{st1.ApparentPosition, st2.ApparentPosition} {
		if math.IsNaN(float64(p.X)) || math.IsNaN(float64(p.Y)) || math.IsNaN(float64(p.Z)) ||
			math.IsInf(float64(p.X), 0) || math.IsInf(float64(p.Y), 0) || math.IsInf(float64(p.Z), 0) {
			t.Fatalf("non-finite ApparentPosition from Evaluate: %+v", p)
		}
	}

	_, mixer, _ := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: 8000, Channels: 2})
	mixer.SetAcoustics(eng)
	mixer.SetListener3D(nanL)
	fx := mixer.PCMEffect(makeSinePCM(440, 0.5, 4096, 8000, 1), "sfx", 4)
	pb := fx.Play3D(sound.V3(nan, 0, -5), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	mixer.StepAcoustics(16 * time.Millisecond)
	if occ.count != 0 {
		t.Fatalf("Play3D/StepAcoustics with non-finite coordinates called occluder %d times, want 0", occ.count)
	}
	app := pb.ApparentPosition()
	if math.IsNaN(float64(app.X)) || math.IsNaN(float64(app.Y)) || math.IsNaN(float64(app.Z)) {
		t.Fatalf("Playback3D.ApparentPosition propagated NaN: %+v", app)
	}
}

func TestPortalRoutingUnobstructedCrossZoneAndDistantDoor(t *testing.T) {
	roomA := sound.Zone{Name: "roomA", Shape: sound.BoxZone{Min: sound.V3(-100, -5, -5), Max: sound.V3(100, 5, 5)}, Bus: "roomA"}
	roomB := sound.Zone{Name: "roomB", Shape: sound.BoxZone{Min: sound.V3(-100, -5, -15), Max: sound.V3(100, 5, -5)}, Bus: "roomB"}
	zr := sound.NewZoneRouter("outdoor", roomA, roomB)

	listener := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      20,
	}

	// 1. Unobstructed cross-zone LOS must NOT detour through a doorway or apply portal muffling.
	emptyOcc := &boxWorldOccluder{}
	engOpen := sound.NewAcousticEngine(sound.AcousticConfig{Occluder: emptyOcc, SmoothTime: -1})
	engOpen.SetZoneRouter(zr)
	engOpen.AddPortal(sound.AcousticPortal{
		ID:       "side_door",
		ZoneA:    "roomA",
		ZoneB:    "roomB",
		Position: sound.V3(8, 0, -5),
		Normal:   sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Width:    2,
		Height:   3,
		Openness: 1,
	})
	src := sound.V3(-2, 0, -8)
	stOpen := engOpen.Evaluate(listener, src, sound.Spatial3DOptions{})
	if stOpen.ViaPortal {
		t.Fatalf("unobstructed cross-zone LOS should not route via portal: %+v", stOpen)
	}
	if stOpen.ApparentPosition != src || stOpen.DirectGain != 1 || stOpen.CutoffHz != 0 {
		t.Fatalf("unobstructed cross-zone LOS altered direct audio: %+v", stOpen)
	}

	// 2. Distant door beyond Far must NOT silence a closer behind-wall source.
	wallOcc := &boxWorldOccluder{}
	wallOcc.addBox(sound.V3(0, 0, -5), sound.V3(100, 4, 0.25), sound.AcousticMaterialWood)
	engWall := sound.NewAcousticEngine(sound.AcousticConfig{Occluder: wallOcc, SmoothTime: -1})
	engWall.SetZoneRouter(zr)
	engWall.AddPortal(sound.AcousticPortal{
		ID:       "far_door",
		ZoneA:    "roomA",
		ZoneB:    "roomB",
		Position: sound.V3(40, 0, -5), // path len > 80 >> Far(20)
		Normal:   sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Width:    2,
		Height:   3,
		Openness: 0,
	})
	srcClose := sound.V3(0, 0, -7) // directDist = 7 < Far(20)
	closedSt := engWall.Evaluate(listener, srcClose, sound.Spatial3DOptions{})
	closedAudible := listener.Spatialize(closedSt.ApparentPosition, sound.Spatial3DOptions{}).Gain * closedSt.DirectGain

	engWall.SetPortalOpenness("far_door", 1)
	farOpenSt := engWall.Evaluate(listener, srcClose, sound.Spatial3DOptions{})
	farOpenAudible := listener.Spatialize(farOpenSt.ApparentPosition, sound.Spatial3DOptions{}).Gain * farOpenSt.DirectGain
	if farOpenSt.ViaPortal {
		t.Fatalf("door beyond Far should not route audio: %+v", farOpenSt)
	}
	if !(farOpenAudible >= closedAudible-1e-4 && farOpenAudible > 0.1) {
		t.Fatalf("opening distant door beyond Far silenced source: closed=%v open=%v", closedAudible, farOpenAudible)
	}

	// 3. Moderately distant door inside Far must never drop total audible gain below direct wall transmission.
	engMid := sound.NewAcousticEngine(sound.AcousticConfig{Occluder: wallOcc, SmoothTime: -1})
	engMid.SetZoneRouter(zr)
	engMid.AddPortal(sound.AcousticPortal{
		ID:       "mid_door",
		ZoneA:    "roomA",
		ZoneB:    "roomB",
		Position: sound.V3(8, 0, -5), // totalLen ~= 9.4 + 8.2 = 17.6 < Far(20)
		Normal:   sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Width:    2,
		Height:   3,
		Openness: 1,
	})
	midSt := engMid.Evaluate(listener, srcClose, sound.Spatial3DOptions{})
	midAudible := listener.Spatialize(midSt.ApparentPosition, sound.Spatial3DOptions{}).Gain * midSt.DirectGain
	if !(midAudible >= closedAudible-1e-4) {
		t.Fatalf("opening moderately distant door reduced audible gain: closed=%v open=%v", closedAudible, midAudible)
	}
}

func TestStepAcousticsRoundRobinCursorFairness(t *testing.T) {
	occ := &boxWorldOccluder{}
	occ.addBox(sound.V3(0, 0, -4), sound.V3(20, 4, 0.25), sound.AcousticMaterialConcrete)

	_, mixer, _ := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: 8000, Channels: 2})
	eng := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder:       occ,
		UpdateInterval: 50 * time.Millisecond,
		RaycastBudget:  1,
		SampleRays:     1,
		SmoothTime:     -1,
	})
	mixer.SetAcoustics(eng)
	mixer.SetListener3D(sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0)})

	fx := mixer.PCMEffect(makeSinePCM(440, 0.5, 4096, 8000, 1), "sfx", 8)
	// Voice 0 skips occlusion; voices 1..3 start unoccluded then move behind the wall.
	_ = fx.Play3D(sound.V3(0, 0, -2), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{DisableOcclusion: true})
	v1 := fx.Play3D(sound.V3(0, 0, -2), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	v2 := fx.Play3D(sound.V3(0, 0, -2), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	v3 := fx.Play3D(sound.V3(0, 0, -2), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})

	v1.SetPosition(sound.V3(0, 0, -8))
	v2.SetPosition(sound.V3(0, 0, -8))
	v3.SetPosition(sound.V3(0, 0, -8))

	// With budget=1 and voice 0 disabled, 3 steps must update v1, v2, AND v3 (without starving v3!).
	mixer.StepAcoustics(50 * time.Millisecond)
	mixer.StepAcoustics(16 * time.Millisecond)
	mixer.StepAcoustics(16 * time.Millisecond)
	if !(v1.Occlusion() > 0.5 && v2.Occlusion() > 0.5 && v3.Occlusion() > 0.5) {
		t.Fatalf("round-robin cursor starved voice: occ = (%v, %v, %v), want all > 0.5",
			v1.Occlusion(), v2.Occlusion(), v3.Occlusion())
	}
}

func TestPlayback3DSetPositionUpdatesApparentPositionImmediately(t *testing.T) {
	_, mixer, _ := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: 8000, Channels: 2})
	eng := sound.NewAcousticEngine(sound.AcousticConfig{Occluder: &boxWorldOccluder{}, SmoothTime: -1})
	mixer.SetAcoustics(eng)
	mixer.SetListener3D(sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0)})

	fx := mixer.PCMEffect(makeSinePCM(440, 0.5, 4096, 8000, 1), "sfx", 4)
	pb := fx.Play3D(sound.V3(-5, 0, -5), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	if !(pb.Pan() < -0.5) {
		t.Fatalf("initial pan = %v, want < -0.5", pb.Pan())
	}

	// Move playback to the right WITHOUT calling StepAcoustics yet: ApparentPosition and Pan must update immediately!
	nextPos := sound.V3(5, 0, -5)
	pb.SetPosition(nextPos)
	if got := pb.ApparentPosition(); got != nextPos {
		t.Fatalf("ApparentPosition after SetPosition = %+v, want %+v", got, nextPos)
	}
	if got := pb.AcousticState().ApparentPosition; got != nextPos {
		t.Fatalf("AcousticState().ApparentPosition after SetPosition = %+v, want %+v", got, nextPos)
	}
	if !(pb.Pan() > 0.5) {
		t.Fatalf("Pan after SetPosition = %v, want > 0.5", pb.Pan())
	}
}

func TestAcousticPortalRoutingBeyondFarWithFarModeClamp(t *testing.T) {
	occ := &boxWorldOccluder{}
	occ.addBox(sound.V3(0, 0, -5), sound.V3(12, 4, 0.25), sound.AcousticMaterialConcrete)

	roomA := sound.Zone{Name: "roomA", Shape: sound.BoxZone{Min: sound.V3(-12, -4, -5), Max: sound.V3(12, 4, 5)}, Bus: "roomA"}
	roomB := sound.Zone{Name: "roomB", Shape: sound.BoxZone{Min: sound.V3(-12, -4, -15), Max: sound.V3(12, 4, -5)}, Bus: "roomB"}

	eng := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder:   occ,
		SmoothTime: -1,
	})
	eng.SetZoneRouter(sound.NewZoneRouter("outdoor", roomA, roomB))
	eng.AddPortal(sound.AcousticPortal{
		ID:       "door_right",
		ZoneA:    "roomA",
		ZoneB:    "roomB",
		Position: sound.V3(6, 0, -5),
		Normal:   sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Width:    2,
		Height:   3,
		Openness: 1,
	})

	// Direct distance from (0,0,0) to (-4,0,-8) is ~8.94 (< Far=12).
	// Portal path through (6,0,-5) is hypot(6,5) + hypot(10,3) ≈ 7.81 + 10.44 = 18.25 (> Far=12).
	baseListener := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     2,
		Far:      12,
		Rolloff:  sound.RolloffInverse,
	}
	src := sound.V3(-4, 0, -8)

	// In FarModeCull, portal path exceeds Far so portal distance gain is 0 and portal routing does not engage.
	cullState := eng.Evaluate(baseListener, src, sound.Spatial3DOptions{})
	if cullState.ViaPortal {
		t.Fatalf("FarModeCull with portal path > Far unexpectedly routed via portal: %+v", cullState)
	}

	// In FarModeClamp, portal path clamps at Far with non-zero gain, engaging portal routing and raising DirectGain.
	clampState := eng.Evaluate(baseListener, src, sound.Spatial3DOptions{FarMode: sound.FarModeClamp})
	if !clampState.ViaPortal {
		t.Fatalf("FarModeClamp with portal path > Far should route via portal: %+v", clampState)
	}
	if !(clampState.DirectGain > cullState.DirectGain) {
		t.Fatalf("FarModeClamp portal DirectGain (%v) should exceed FarModeCull direct wall gain (%v)", clampState.DirectGain, cullState.DirectGain)
	}
}
