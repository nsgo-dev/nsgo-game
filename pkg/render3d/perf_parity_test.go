package render3d_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestQueueVisibleLazyAcrossFrames(t *testing.T) {
	vp := math3d.OrthoNO(-5, 5, -5, 5, 0.1, 100)
	var q render3d.Queue
	inView := math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -2}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: -1}}
	outView := math3d.AABB{Min: math3d.Vec3{X: 50, Y: 50, Z: -2}, Max: math3d.Vec3{X: 51, Y: 51, Z: -1}}

	// Frame 1: item 1 visible, item 2 culled; do not call Visible yet.
	q.Build(vp, math3d.Vec3Zero(), []render3d.DrawItem{
		{ID: 1, MeshID: 1, WorldBounds: inView},
		{ID: 2, MeshID: 1, WorldBounds: outView},
	})
	// Frame 2: swap visibility, then query Visible.
	q.Build(vp, math3d.Vec3Zero(), []render3d.DrawItem{
		{ID: 1, MeshID: 1, WorldBounds: outView},
		{ID: 2, MeshID: 1, WorldBounds: inView},
	})
	if q.Visible(1) || !q.Visible(2) {
		t.Fatalf("frame 2 Visible: 1=%v 2=%v, want false, true", q.Visible(1), q.Visible(2))
	}
	// Reset clears Visible.
	q.ResetVisibilityHistory()
	if q.Visible(2) {
		t.Fatal("Visible(2) still true after ResetVisibilityHistory")
	}
}

func TestQueueOpaqueAndTransparentSortParity(t *testing.T) {
	vp := math3d.OrthoNO(-100, 100, -100, 100, 0.1, 200)
	var q render3d.Queue
	items := []render3d.DrawItem{
		{ID: 10, PipelineID: 1, MaterialID: 2, MeshID: 3, Blend: render3d.BlendOpaque, WorldBounds: math3d.AABB{Min: math3d.Vec3{Z: -30}, Max: math3d.Vec3{Z: -29}}},
		{ID: 11, PipelineID: 1, MaterialID: 2, MeshID: 3, Blend: render3d.BlendOpaque, WorldBounds: math3d.AABB{Min: math3d.Vec3{Z: -10}, Max: math3d.Vec3{Z: -9}}},
		{ID: 12, PipelineID: 1, MaterialID: 2, MeshID: 3, Blend: render3d.BlendAlphaMask, WorldBounds: math3d.AABB{Min: math3d.Vec3{Z: -5}, Max: math3d.Vec3{Z: -4}}},
		{ID: 20, PipelineID: 2, MaterialID: 1, MeshID: 4, Blend: render3d.BlendAlphaBlend, WorldBounds: math3d.AABB{Min: math3d.Vec3{Z: -10}, Max: math3d.Vec3{Z: -9}}},
		{ID: 21, PipelineID: 2, MaterialID: 1, MeshID: 4, Blend: render3d.BlendAlphaBlend, WorldBounds: math3d.AABB{Min: math3d.Vec3{Z: -40}, Max: math3d.Vec3{Z: -39}}},
		{ID: 22, PipelineID: 2, MaterialID: 1, MeshID: 2, Blend: render3d.BlendAlphaBlend, WorldBounds: math3d.AABB{Min: math3d.Vec3{Z: -40}, Max: math3d.Vec3{Z: -39}}},
	}
	plan := q.Build(vp, math3d.Vec3Zero(), items)
	for i := 1; i < len(plan.Opaque); i++ {
		if render3d.DefaultOpaqueSort(plan.Opaque[i-1], plan.Opaque[i]) > 0 {
			t.Fatalf("opaque out of order at %d: %+v > %+v", i, plan.Opaque[i-1], plan.Opaque[i])
		}
	}
	for i := 1; i < len(plan.Transparent); i++ {
		if render3d.DefaultTransparentSort(plan.Transparent[i-1], plan.Transparent[i]) > 0 {
			t.Fatalf("transparent out of order at %d: %+v > %+v", i, plan.Transparent[i-1], plan.Transparent[i])
		}
	}
	// Back-to-front transparent: z=-40 (MeshID 2 then MeshID 4) before z=-10.
	if len(plan.Transparent) != 3 || plan.Transparent[0].ID != 22 || plan.Transparent[1].ID != 21 || plan.Transparent[2].ID != 20 {
		t.Fatalf("transparent order IDs = [%d, %d, %d], want [22, 21, 20]", plan.Transparent[0].ID, plan.Transparent[1].ID, plan.Transparent[2].ID)
	}
}

func TestAppendJointMatricesIdentityPaddingExact(t *testing.T) {
	j0 := math3d.Translate(math3d.Vec3{X: 1, Y: 2, Z: 3})
	buf, err := render3d.AppendJointMatrices(nil, []math3d.Mat4{j0})
	if err != nil {
		t.Fatalf("AppendJointMatrices: %v", err)
	}
	if len(buf) != render3d.SkinUniformSize {
		t.Fatalf("len = %d, want %d", len(buf), render3d.SkinUniformSize)
	}
	ident := math3d.Mat4Identity()
	wantIdent := make([]byte, 64)
	for i, f := range ident {
		binary.LittleEndian.PutUint32(wantIdent[i*4:], math.Float32bits(f))
	}
	for slot := 1; slot < render3d.MaxSkinJoints; slot++ {
		got := buf[slot*64 : (slot+1)*64]
		if !bytes.Equal(got, wantIdent) {
			t.Fatalf("padded joint %d is not identity", slot)
		}
	}
}
