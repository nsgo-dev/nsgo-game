package scenemodel

import (
	"math"
	"testing"
)

func TestGPUPickIDRangeBoundaryAndClampOverflow(t *testing.T) {
	// Boundary allocation at math.MaxUint32 must succeed without wrapping to 0,
	// and any subsequent allocation must return an overflow error.
	nextID := uint64(math.MaxUint32) - 1
	base, err := allocPickIDRange(&nextID, 2)
	if err != nil {
		t.Fatalf("allocPickIDRange(MaxUint32-1, 2): %v", err)
	}
	if base != math.MaxUint32-1 || nextID != uint64(math.MaxUint32)+1 {
		t.Fatalf("got base=%d nextID=%d, want base=%d nextID=%d", base, nextID, uint32(math.MaxUint32-1), uint64(math.MaxUint32)+1)
	}
	if _, err := allocPickIDRange(&nextID, 1); err == nil {
		t.Fatal("expected overflow error after exhausting math.MaxUint32")
	}

	// ResolveID on a range ending at math.MaxUint32 must not overflow uint32 addition.
	plan := &GPUPickPlan{
		ranges: []gpuPickRange{{
			baseID:        math.MaxUint32 - 1,
			count:         2,
			instanced:     true,
			drawableIndex: 3,
			partIndex:     1,
			objectID:      "max_id",
		}},
	}
	h0, ok0 := plan.ResolveID(math.MaxUint32 - 1)
	if !ok0 || h0.InstanceID != 0 || h0.ObjectID != "max_id" {
		t.Fatalf("ResolveID(MaxUint32-1) = (%+v, %v), want InstanceID=0", h0, ok0)
	}
	h1, ok1 := plan.ResolveID(math.MaxUint32)
	if !ok1 || h1.InstanceID != 1 || h1.ObjectID != "max_id" {
		t.Fatalf("ResolveID(MaxUint32) = (%+v, %v), want InstanceID=1", h1, ok1)
	}
	if _, ok := plan.ResolveID(math.MaxUint32 - 2); ok {
		t.Fatal("ResolveID(MaxUint32-2) unexpectedly matched")
	}
	if _, ok := plan.ResolveID(0); ok {
		t.Fatal("ResolveID(0) must always miss")
	}

	// clampPickRect must not overflow on huge rect coordinates or viewport sizes.
	if _, ok := clampPickRect(GPUPickRect{X: math.MaxInt, Y: 0, Width: 10, Height: 10}, 128, 128); ok {
		t.Fatal("expected out-of-bounds MaxInt rect to clamp empty")
	}
	r, ok := clampPickRect(GPUPickRect{X: -5, Y: -5, Width: 20, Height: 20}, 1e30, 1e30)
	if !ok || r.X != 0 || r.Y != 0 || r.Width != 15 || r.Height != 15 {
		t.Fatalf("clampPickRect(large view) = (%+v, %v), want (0,0,15,15)", r, ok)
	}
}
