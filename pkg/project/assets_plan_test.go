package project_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestAssetsPlanRoundTripAndDeterministic(t *testing.T) {
	plan := &project.AssetsPlan{Version: project.AssetsPlanVersion, Batches: []project.AssetsPlanBatch{{ID: "characters", Approval: "approved-by-ana", Assets: []project.AssetsPlanItem{{ID: "hero", Kind: "model", Target: "art/hero.glb", Priority: "high", Placeholder: "art/hero-placeholder.png", Notes: "full-body rig", Status: "planned", Generator: "mesh-gen", MaxRetries: 2, Reuse: 1, FallbackReason: "placeholder until rig is ready"}}}}}
	raw, err := project.EncodeAssetsPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := project.ParseAssetsPlan(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := project.EncodeAssetsPlan(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, again) {
		t.Fatal("assets plan encoding is not deterministic")
	}
	if !strings.HasPrefix(string(raw), project.AssetsPlanSchemaComment+"\n") {
		t.Fatal("missing schema comment")
	}
}

func TestAssetsPlanRejectsInvalidDocuments(t *testing.T) {
	cases := []struct{ name, data, want string }{
		{"unknown field", "version: 1\nextra: true\n", "extra"},
		{"duplicate item", "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: a.png\n        priority: high\n  - id: b\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: b.png\n        priority: low\n", "duplicate"},
		{"absolute target", "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: /tmp/a.png\n        priority: high\n", "project-relative"},
		{"unknown status", "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: a.png\n        priority: high\n        status: waiting\n", "unsupported assets plan status"},
		{"negative retries", "version: 1\nbatches:\n  - id: a\n    approval: ok\n    assets:\n      - id: same\n        kind: image\n        target: a.png\n        priority: high\n        maxRetries: -1\n", "non-negative"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := project.ParseAssetsPlan([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
