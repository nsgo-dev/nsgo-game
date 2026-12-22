package thumbcache

import (
	"slices"
	"testing"
)

// TestMaterialDepsIncludeTintMask checks that a material's tint mask image is a thumbnail dependency, so repainting the mask invalidates the cached material thumbnail that scenemodel renders with it.
func TestMaterialDepsIncludeTintMask(t *testing.T) {
	src := []byte("type: material\nversion: 1\ntexture: textures/knight.png\ntintMask:\n  texture: textures/knight_mask.png\n  colors: ['#c03030']\n")
	deps := collectDependencies(t.TempDir(), "materials/knight.material.yaml", KindMaterial, src)
	if !slices.Contains(deps, "textures/knight_mask.png") {
		t.Errorf("deps = %v, want textures/knight_mask.png", deps)
	}
}
