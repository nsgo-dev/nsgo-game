package repocheck_test

import (
	"strings"
	"testing"
)

// TestCameraDoesNotLinkResourceHub keeps pkg/camera, a runtime primitive 2D and 3D games both use, off pkg/resource: that package reads every resource kind and links glTF decoders, 3D physics and the settings widgets. camera names its easings through the standard-library-only pkg/resource/interp instead (#4192).
func TestCameraDoesNotLinkResourceHub(t *testing.T) {
	deps := runGoListDeps(t, "", nil, "./pkg/camera")
	if _, ok := deps["github.com/nsgo-dev/nsgo-game/pkg/resource/interp"]; !ok {
		t.Fatal("./pkg/camera no longer depends on pkg/resource/interp; update this test")
	}
	for _, pkg := range []string{
		"github.com/nsgo-dev/nsgo-game/pkg/resource",
		"github.com/nsgo-dev/nsgo-game/pkg/gltf",
		"github.com/nsgo-dev/nsgo-game/pkg/physics3d",
		"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget",
	} {
		if _, ok := deps[pkg]; ok {
			t.Errorf("./pkg/camera must not depend on %s", pkg)
		}
	}

	for pkg := range runGoListDeps(t, "", nil, "./pkg/resource/interp") {
		if pkg != "github.com/nsgo-dev/nsgo-game/pkg/resource/interp" && strings.HasPrefix(pkg, "github.com/nsgo-dev/") {
			t.Errorf("./pkg/resource/interp must import only the standard library, but depends on %s", pkg)
		}
	}
}
