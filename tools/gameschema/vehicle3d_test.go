package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
)

func TestVehicle3DTrackSchemaMatchesLoader(t *testing.T) {
	s := schemaAt(t, vehicle3d.TrackSchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != vehicle3d.TrackSchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	gateDef := s.Definitions["CheckpointGate"]
	if gateDef == nil {
		t.Fatal("missing CheckpointGate definition")
	}
	he := gateDef.Property("halfExtents")
	if he == nil || he.Items == nil || he.Items.ExclusiveMinimum == nil || *he.Items.ExclusiveMinimum != 0 || he.Items.Minimum != nil {
		t.Fatalf("CheckpointGate.halfExtents.items bounds = (min=%v, exclMin=%v), want (nil, 0)", he.Items.Minimum, he.Items.ExclusiveMinimum)
	}

	data, err := os.ReadFile(filepath.Join(root, "pkg", "vehicle3d", "testdata", "stadium.track.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte(vehicle3d.TrackSchemaComment+"\n")) {
		t.Fatalf("stadium.track.yaml does not start with %q", vehicle3d.TrackSchemaComment)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("vehicle3d track schema refused testdata/stadium.track.yaml: %v", err)
	}

	valid := []string{
		"version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n",
		"version: 1\nname: oval\nlaps: 3\ncheckpoints:\n  - name: start\n    center: [0, 1, 0]\n    halfExtents: [6, 2, 0.5]\n    rotation: [0, 0, 0, 1]\n  - center: [20, 1, 0]\n    halfExtents: [6, 2, 0.5]\nracingLine:\n  - position: [0, 0, 0]\n    targetSpeed: 18\n",
	}
	for i, doc := range valid {
		if err := s.ValidateYAML([]byte(doc)); err != nil {
			t.Errorf("valid[%d] rejected by schema: %v", i, err)
		}
	}

	invalid := []string{
		"version: 2\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n",
		"version: 1\nlaps: 0\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n",
		"version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n",
		"version: 1\ncheckpoints:\n  - center: [0, 1]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n",
		"version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 0, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n",
		"version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [-5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n",
		"version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n    rotation: [0, 0, 1]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n",
		"version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\nracingLine:\n  - position: [0, 0, 0]\n    targetSpeed: -1\n",
		"version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\nunknownKey: true\n",
	}
	for i, doc := range invalid {
		if err := s.ValidateYAML([]byte(doc)); err == nil {
			t.Errorf("invalid[%d] accepted by schema:\n%s", i, doc)
		}
	}
}
