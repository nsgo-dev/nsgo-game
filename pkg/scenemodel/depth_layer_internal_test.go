package scenemodel

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestEncodeDrawUniformWritesDepthLayer checks that every part's draw uniform carries its clamped Material.DepthLayer in draw_ext.x, for PBR, toon and transmissive parts alike, and that a transmissive part keeps its transmission and IOR in trans_params after it.
func TestEncodeDrawUniformWritesDepthLayer(t *testing.T) {
	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	vec4At := func(out []byte, offset int) [4]float32 {
		var v [4]float32
		for i := range v {
			v[i] = math.Float32frombits(binary.LittleEndian.Uint32(out[offset+4*i:]))
		}
		return v
	}
	var dst [sceneTransDrawUniformSize]byte
	for _, tc := range []struct {
		layer, want float32
	}{
		{0, 0},
		{1, 1},
		{-2.5, -2.5},
		{40, render3d.MaxDepthLayer},
		{-40, -render3d.MaxDepthLayer},
		{float32(math.NaN()), 0},
	} {
		pbr := Material{DepthLayer: tc.layer}
		out := encodePartDrawUniform(&u, &pbr, nil, dst[:])
		if len(out) != sceneToonDrawUniformSize {
			t.Fatalf("PBR: encoded %d bytes, want %d", len(out), sceneToonDrawUniformSize)
		}
		if got := vec4At(out, drawExtOffset); got != [4]float32{tc.want, 0, 0, 0} {
			t.Errorf("PBR layer %v: draw_ext = %v, want x = %v", tc.layer, got, tc.want)
		}
		toon := Material{Shading: MaterialToon, Toon: ToonShading{Bands: 3}, DepthLayer: tc.layer}
		if got := vec4At(encodePartDrawUniform(&u, &toon, nil, dst[:]), drawExtOffset); got != [4]float32{tc.want, 0, 0, 0} {
			t.Errorf("toon layer %v: draw_ext = %v, want x = %v", tc.layer, got, tc.want)
		}
		trans := Material{Transmission: 0.75, IOR: 1.33, DepthLayer: tc.layer}
		out = encodeTransDrawUniform(dst[:], &u, &trans)
		if len(out) != sceneTransDrawUniformSize {
			t.Fatalf("transmissive: encoded %d bytes, want %d", len(out), sceneTransDrawUniformSize)
		}
		if got := vec4At(out, drawExtOffset); got != [4]float32{tc.want, 0, 0, 0} {
			t.Errorf("transmissive layer %v: draw_ext = %v, want x = %v", tc.layer, got, tc.want)
		}
		if got := vec4At(out, sceneDrawUniformSize); got[0] != 0.75 || got[1] != 1.33 {
			t.Errorf("transmissive layer %v: trans_params = %v, want transmission 0.75 and IOR 1.33", tc.layer, got)
		}
	}
}

// TestSurfaceMapUniformCarriesDepthLayer checks that the surface-map pipeline, which draws parts with per-slot UVs, alpha, bump, displacement or detail maps through its own SceneSurfaceUniform, writes the clamped depth layer into layer_meta.y and passes it to apply_depth_layer in its vertex stage.
func TestSurfaceMapUniformCarriesDepthLayer(t *testing.T) {
	if src := sceneSurfaceMapWGSL(0); !strings.Contains(src, "out.clip = apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(sm_draw.layer_meta.y));") {
		t.Fatal("surface-map vertex stage does not apply layer_meta.y with apply_depth_layer")
	}
	r := &Renderer{opts: RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm}}
	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	var dst [sceneSurfaceUniformSize]byte
	for _, tc := range []struct{ layer, want float32 }{
		{0, 0},
		{2, 2},
		{40, render3d.MaxDepthLayer},
		{float32(math.NaN()), 0},
	} {
		m := Material{DepthLayer: tc.layer}
		out := r.encodeSceneSurfaceUniform(dst[:], &m, math3d.Mat4Identity(), &u, nil, nil, false, render3d.MaterialSlotUVs{})
		if got := math.Float32frombits(binary.LittleEndian.Uint32(out[756:])); got != tc.want {
			t.Errorf("layer %v: layer_meta.y = %v, want %v", tc.layer, got, tc.want)
		}
	}
}
