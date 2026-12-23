package sceneformat_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestReflectionAndLightProbesRoundTripAndValidation(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Probe Room",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:   "refl_main",
					Name: "Room Reflection Probe",
					Y:    1.5,
					ReflectionProbe: &sceneformat.ReflectionProbeDoc{
						Center:        &[3]float32{0, 0.5, 0},
						Size:          &[3]float32{12, 5, 10},
						BlendDistance: 0.75,
						Intensity:     sceneformat.Float32(1.2),
						Priority:      2,
						BoxProjection: sceneformat.Bool(true),
						Resolution:    64,
						Cubemap:       "probes/room_refl.hdr",
					},
				},
				{
					ID:   "lpg_main",
					Name: "Room Light Probe Grid",
					Y:    1.5,
					LightProbeGrid: &sceneformat.LightProbeGridDoc{
						Center:    &[3]float32{0, 0.25, 0},
						Size:      &[3]float32{10, 4, 8},
						Counts:    &[3]int{3, 2, 3},
						Intensity: sceneformat.Float32(0.9),
						Data:      "probes/room_lpg.probes.yaml",
					},
				},
			},
		}},
	}

	raw1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(raw1)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	raw2, err := sceneformat.Encode(parsed)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("round-trip mismatch:\n%s\nvs\n%s", raw1, raw2)
	}

	rp := parsed.Layers[0].Objects[0].ReflectionProbe
	if rp == nil || rp.Cubemap != "probes/room_refl.hdr" || rp.EffectiveIntensity() != 1.2 || !rp.EffectiveBoxProjection() || rp.EffectiveResolution() != 64 {
		t.Fatalf("parsed ReflectionProbe = %+v", rp)
	}
	lpg := parsed.Layers[0].Objects[1].LightProbeGrid
	if lpg == nil || lpg.Data != "probes/room_lpg.probes.yaml" || lpg.EffectiveCounts() != ([3]int{3, 2, 3}) || lpg.EffectiveIntensity() != 0.9 {
		t.Fatalf("parsed LightProbeGrid = %+v", lpg)
	}

	// Version 3 rejects probes.
	v3 := doc.Clone()
	v3.Version = 3
	if err := sceneformat.Validate(v3); err == nil || !strings.Contains(err.Error(), "version 4") {
		t.Errorf("v3 validate err = %v, want version 4 error", err)
	}

	// Bad reflection probe cubemap extension rejected.
	badCubemap := doc.Clone()
	badCubemap.Layers[0].Objects[0].ReflectionProbe.Cubemap = "probes/room.png"
	if err := sceneformat.Validate(badCubemap); err == nil {
		t.Error("expected error for non-HDR cubemap path")
	}

	// A prefiltered KTX2 cubemap is accepted in any case.
	for _, p := range []string{"probes/room.ktx2", "probes/room.KTX2", "probes/room.pic"} {
		ktxCubemap := doc.Clone()
		ktxCubemap.Layers[0].Objects[0].ReflectionProbe.Cubemap = p
		if err := sceneformat.Validate(ktxCubemap); err != nil {
			t.Errorf("cubemap %q: Validate = %v, want nil", p, err)
		}
	}

	// Non-positive probe size rejected.
	badSize := doc.Clone()
	badSize.Layers[0].Objects[0].ReflectionProbe.Size = &[3]float32{4, 0, 4}
	if err := sceneformat.Validate(badSize); err == nil {
		t.Error("expected error for zero Y extent in reflection probe size")
	}

	// Excessive grid counts rejected.
	badCounts := doc.Clone()
	badCounts.Layers[0].Objects[1].LightProbeGrid.Counts = &[3]int{100, 100, 100}
	if err := sceneformat.Validate(badCounts); err == nil {
		t.Error("expected error for oversized light probe grid counts")
	}

	// Merge disjoint edits on probes cleanly.
	ours := doc.Clone()
	theirs := doc.Clone()
	ours.Layers[0].Objects[0].ReflectionProbe.BlendDistance = 1.5
	ours.Layers[0].Objects[1].LightProbeGrid.Counts = &[3]int{4, 2, 3}
	theirs.Layers[0].Objects[0].ReflectionProbe.Priority = 5
	theirs.Layers[0].Objects[1].LightProbeGrid.Data = "probes/room_v2.probes.yaml"

	res, err := sceneformat.Merge(doc, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("expected clean probe merge, got conflicts: %+v", res.Conflicts)
	}
	gotRP := res.Doc.Layers[0].Objects[0].ReflectionProbe
	gotLPG := res.Doc.Layers[0].Objects[1].LightProbeGrid
	if gotRP.BlendDistance != 1.5 || gotRP.Priority != 5 {
		t.Errorf("merged ReflectionProbe = %+v, want blendDistance=1.5 priority=5", gotRP)
	}
	if *gotLPG.Counts != ([3]int{4, 2, 3}) || gotLPG.Data != "probes/room_v2.probes.yaml" {
		t.Errorf("merged LightProbeGrid = %+v", gotLPG)
	}
}

func TestSphereReflectionProbeClipAndPlanarProbe(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Planar And Sphere Probes",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:   "sphere_probe",
					Name: "Sphere Reflection Probe",
					Y:    2.0,
					ReflectionProbe: &sceneformat.ReflectionProbeDoc{
						Shape:         sceneformat.ReflectionProbeShapeSphere,
						Center:        &[3]float32{0, 0.25, 0},
						Size:          &[3]float32{8, 8, 8},
						BlendDistance: 1.0,
						ClipNear:      sceneformat.Float32(0.2),
						ClipFar:       sceneformat.Float32(50),
						Resolution:    64,
					},
				},
				{
					ID:   "mirror_floor",
					Name: "Mirror Floor",
					Y:    0,
					PlanarReflectionProbe: &sceneformat.PlanarReflectionProbeDoc{
						Size:            &[2]float32{12, 8},
						ClipOffset:      0.02,
						ResolutionScale: sceneformat.Float32(0.5),
						Intensity:       sceneformat.Float32(0.9),
						Roughness:       0.1,
						RoughnessFade:   0.5,
						FresnelPower:    5,
						FresnelF0:       sceneformat.Float32(0.04),
						Tint:            &[3]float32{0.95, 0.98, 1.0},
						BaseColor:       &[3]float32{0.05, 0.05, 0.08},
						Opacity:         sceneformat.Float32(0.95),
					},
				},
			},
		}},
	}

	raw1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(raw1)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	raw2, err := sceneformat.Encode(parsed)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("round-trip mismatch:\n%s\nvs\n%s", raw1, raw2)
	}

	rp := parsed.Layers[0].Objects[0].ReflectionProbe
	if rp == nil || rp.EffectiveShape() != sceneformat.ReflectionProbeShapeSphere || rp.EffectiveClipNear() != 0.2 || rp.EffectiveClipFar() != 50 {
		t.Fatalf("parsed ReflectionProbe = %+v", rp)
	}
	pp := parsed.Layers[0].Objects[1].PlanarReflectionProbe
	if pp == nil || pp.EffectiveSize() != ([2]float32{12, 8}) || pp.ClipOffset != 0.02 || pp.EffectiveResolutionScale() != 0.5 || pp.EffectiveIntensity() != 0.9 || pp.EffectiveOpacity() != 0.95 {
		t.Fatalf("parsed PlanarReflectionProbe = %+v", pp)
	}

	// Default reflection probe omits shape/clipNear/clipFar and defaults cleanly.
	defRP := &sceneformat.ReflectionProbeDoc{}
	if defRP.EffectiveShape() != sceneformat.ReflectionProbeShapeBox || defRP.EffectiveClipNear() != sceneformat.DefaultReflectionProbeClipNear || defRP.EffectiveClipFar() != sceneformat.DefaultReflectionProbeClipFar {
		t.Fatalf("default ReflectionProbe helpers unexpected: shape=%q near=%v far=%v", defRP.EffectiveShape(), defRP.EffectiveClipNear(), defRP.EffectiveClipFar())
	}

	// Validation failure cases on ReflectionProbeDoc.
	for _, tc := range []struct {
		name   string
		mutate func(*sceneformat.ReflectionProbeDoc)
	}{
		{"invalid shape", func(p *sceneformat.ReflectionProbeDoc) { p.Shape = "cylinder" }},
		{"zero clipNear", func(p *sceneformat.ReflectionProbeDoc) { p.ClipNear = sceneformat.Float32(0) }},
		{"negative clipNear", func(p *sceneformat.ReflectionProbeDoc) { p.ClipNear = sceneformat.Float32(-1) }},
		{"zero clipFar", func(p *sceneformat.ReflectionProbeDoc) { p.ClipFar = sceneformat.Float32(0) }},
		{"clipFar equals clipNear", func(p *sceneformat.ReflectionProbeDoc) {
			p.ClipNear = sceneformat.Float32(5)
			p.ClipFar = sceneformat.Float32(5)
		}},
		{"clipFar less than clipNear", func(p *sceneformat.ReflectionProbeDoc) {
			p.ClipNear = sceneformat.Float32(5)
			p.ClipFar = sceneformat.Float32(2)
		}},
		{"clipFar less than default clipNear", func(p *sceneformat.ReflectionProbeDoc) {
			p.ClipNear = nil
			p.ClipFar = sceneformat.Float32(0.01)
		}},
	} {
		bad := doc.Clone()
		tc.mutate(bad.Layers[0].Objects[0].ReflectionProbe)
		if err := sceneformat.Validate(bad); err == nil {
			t.Errorf("%s: expected validation error, got nil", tc.name)
		}
	}

	// Validation failure cases on PlanarReflectionProbeDoc.
	for _, tc := range []struct {
		name   string
		mutate func(*sceneformat.PlanarReflectionProbeDoc)
	}{
		{"zero depth size", func(p *sceneformat.PlanarReflectionProbeDoc) { p.Size = &[2]float32{4, 0} }},
		{"negative width size", func(p *sceneformat.PlanarReflectionProbeDoc) { p.Size = &[2]float32{-2, 4} }},
		{"zero resolutionScale", func(p *sceneformat.PlanarReflectionProbeDoc) { p.ResolutionScale = sceneformat.Float32(0) }},
		{"resolutionScale > 1", func(p *sceneformat.PlanarReflectionProbeDoc) { p.ResolutionScale = sceneformat.Float32(1.5) }},
		{"intensity > 1", func(p *sceneformat.PlanarReflectionProbeDoc) { p.Intensity = sceneformat.Float32(1.2) }},
		{"negative roughness", func(p *sceneformat.PlanarReflectionProbeDoc) { p.Roughness = -0.1 }},
		{"negative roughnessFade", func(p *sceneformat.PlanarReflectionProbeDoc) { p.RoughnessFade = -0.1 }},
		{"negative fresnelPower", func(p *sceneformat.PlanarReflectionProbeDoc) { p.FresnelPower = -1 }},
		{"fresnelF0 > 1", func(p *sceneformat.PlanarReflectionProbeDoc) { p.FresnelF0 = sceneformat.Float32(1.5) }},
		{"negative tint", func(p *sceneformat.PlanarReflectionProbeDoc) { p.Tint = &[3]float32{1, -0.1, 1} }},
		{"negative baseColor", func(p *sceneformat.PlanarReflectionProbeDoc) { p.BaseColor = &[3]float32{0, 0, -1} }},
		{"opacity > 1", func(p *sceneformat.PlanarReflectionProbeDoc) { p.Opacity = sceneformat.Float32(2) }},
	} {
		bad := doc.Clone()
		tc.mutate(bad.Layers[0].Objects[1].PlanarReflectionProbe)
		if err := sceneformat.Validate(bad); err == nil {
			t.Errorf("%s: expected validation error, got nil", tc.name)
		}
	}

	// Version 3 rejects planarReflectionProbe.
	v3 := doc.Clone()
	v3.Version = 3
	v3.Layers[0].Objects = v3.Layers[0].Objects[1:]
	if err := sceneformat.Validate(v3); err == nil || !strings.Contains(err.Error(), "version 4") {
		t.Errorf("v3 planar probe validate err = %v, want version 4 error", err)
	}

	// Unknown field on planarReflectionProbe is rejected.
	if _, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: m\n        planarReflectionProbe:\n          unknownField: 1\n")); err == nil {
		t.Error("expected unknown field error on planarReflectionProbe")
	}

	// Merge disjoint edits on shape, clipNear/clipFar, and planarReflectionProbe cleanly.
	ours := doc.Clone()
	theirs := doc.Clone()
	ours.Layers[0].Objects[0].ReflectionProbe.ClipNear = sceneformat.Float32(0.1)
	ours.Layers[0].Objects[1].PlanarReflectionProbe.ClipOffset = -0.05
	theirs.Layers[0].Objects[0].ReflectionProbe.ClipFar = sceneformat.Float32(120)
	theirs.Layers[0].Objects[1].PlanarReflectionProbe.Roughness = 0.25

	res, err := sceneformat.Merge(doc, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("expected clean merge, got conflicts: %+v", res.Conflicts)
	}
	gotRP := res.Doc.Layers[0].Objects[0].ReflectionProbe
	gotPP := res.Doc.Layers[0].Objects[1].PlanarReflectionProbe
	if gotRP.EffectiveClipNear() != 0.1 || gotRP.EffectiveClipFar() != 120 {
		t.Errorf("merged ReflectionProbe clips = (%v, %v), want (0.1, 120)", gotRP.EffectiveClipNear(), gotRP.EffectiveClipFar())
	}
	if gotPP.ClipOffset != -0.05 || gotPP.Roughness != 0.25 {
		t.Errorf("merged PlanarReflectionProbe = %+v, want clipOffset=-0.05 roughness=0.25", gotPP)
	}
}
