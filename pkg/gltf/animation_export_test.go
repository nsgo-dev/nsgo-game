package gltf

import "testing"

func TestAnimationValidateForExport(t *testing.T) {
	a := Animation{Name: "walk", Channels: []AnimationChannel{{TargetNode: 0, Path: PathRotation, Interpolation: InterpolationLinear, Stride: 4, Times: []float32{0, 1}, Values: make([]float32, 8)}}}
	if err := a.ValidateForExport(); err != nil {
		t.Fatal(err)
	}
	a.Channels[0].Times[1] = 0
	if err := a.ValidateForExport(); err == nil {
		t.Fatal("expected non-increasing times error")
	}
	a.Channels[0].Times[1] = 1
	a.Channels[0].Values = make([]float32, 4)
	if err := a.ValidateForExport(); err == nil {
		t.Fatal("expected values length error")
	}
}
