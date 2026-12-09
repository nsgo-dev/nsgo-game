package render3d

import (
	"strings"
	"testing"
)

// TestMaterialWithShadowRefusesMissingAnchors checks that materialWithShadow fails rather than returning a shader without the shadow or with a key light that ignores it when a line it rewrites is missing.
func TestMaterialWithShadowRefusesMissingAnchors(t *testing.T) {
	if _, err := materialWithShadow(MaterialWGSL); err != nil {
		t.Fatalf("materialWithShadow(MaterialWGSL): %v", err)
	}
	for _, anchor := range []string{MaterialBindingsWGSL, materialKeyLightWGSL, materialDirectWGSL} {
		src := strings.Replace(MaterialWGSL, anchor, "", 1)
		if _, err := materialWithShadow(src); err == nil {
			t.Errorf("materialWithShadow accepted a shader without %q", anchor)
		}
	}
}
